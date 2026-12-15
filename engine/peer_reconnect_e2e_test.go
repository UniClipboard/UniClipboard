package engine

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/syncdiag"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const reconnectGenerationKey = "identity.runtime_generation"

type reconnectObserver struct {
	once        sync.Once
	rejectOnce  sync.Once
	timeoutOnce sync.Once
	pongTimeout atomic.Bool
	incoming    chan struct{}
	rejected    chan struct{}
	timedOut    chan struct{}
}

func (*reconnectObserver) SyncEpoch() uint64          { return 0 }
func (*reconnectObserver) RecordSync(syncdiag.Record) {}
func (*reconnectObserver) WakeSync()                  {}
func (o *reconnectObserver) LogSyncConnection(r syncdiag.Record) {
	if r.Phase == "session_publish" && r.Direction == "incoming" && r.Result == "succeeded" {
		o.once.Do(func() { close(o.incoming) })
	}
	if r.Phase == "identity_handshake" && r.Direction == "incoming" && r.Result == "failed" && r.Reason == "identity_mismatch" {
		o.rejectOnce.Do(func() { close(o.rejected) })
	}
	if r.Phase == "session_end" && r.Direction == "outgoing" && r.Result == "closed" && r.Reason == "timeout" {
		o.timeoutOnce.Do(func() { close(o.timedOut) })
	}
	if r.Phase == "probe_pong_wait" && r.Direction == "incoming" && r.Result == "failed" && r.Reason == "timeout" {
		o.pongTimeout.Store(true)
	}
}

type reconnectTransport struct {
	*fakeNet
	blockDial   atomic.Bool
	suppressFIN atomic.Bool
	mu          sync.Mutex
	held        []net.Conn
	accepted    *reconnectConn
}

func (tr *reconnectTransport) Dial(ctx context.Context, addr string) (net.Conn, error) {
	if tr.blockDial.Load() {
		return nil, net.ErrClosed
	}
	return tr.fakeNet.Dial(ctx, addr)
}

func (tr *reconnectTransport) Listen(ctx context.Context) (net.Listener, error) {
	ln, err := tr.fakeNet.Listen(ctx)
	if err != nil {
		return nil, err
	}
	return reconnectListener{Listener: ln, transport: tr}, nil
}

type reconnectListener struct {
	net.Listener
	transport *reconnectTransport
}

func (ln reconnectListener) Accept() (net.Conn, error) {
	conn, err := ln.Listener.Accept()
	if err != nil {
		return nil, err
	}
	c := &reconnectConn{Conn: conn, transport: ln.transport}
	ln.transport.mu.Lock()
	ln.transport.accepted = c
	ln.transport.mu.Unlock()
	return c, nil
}

type reconnectConn struct {
	net.Conn
	transport *reconnectTransport
	once      sync.Once
	closeErr  error
}

func (c *reconnectConn) Close() error {
	c.once.Do(func() {
		tr := c.transport
		if !tr.suppressFIN.Load() {
			c.closeErr = c.Conn.Close()
			return
		}
		// Stop local I/O while withholding the socket close from the peer.
		tr.mu.Lock()
		tr.held = append(tr.held, c.Conn)
		tr.mu.Unlock()
		c.closeErr = c.SetDeadline(time.Now())
	})
	return c.closeErr
}

type reconnectBackend struct {
	*tailcat.Plugin
	authority plugin.PeerAuthority
}

func (b *reconnectBackend) SetPeerAuthority(authority plugin.PeerAuthority) {
	b.authority = authority
	b.Plugin.SetPeerAuthority(authority)
}

func (b *reconnectBackend) useLegacyIdentity() {
	b.Plugin.SetPeerAuthority(struct{ plugin.PeerAuthority }{b.authority})
}

type reconnectRuntimeAuthority interface {
	plugin.PeerAuthority
	IdentityHelloWithRuntime(context.Context, rpc.IdentityHello) (rpc.IdentityHelloResult, error)
	CheckPeerWithRuntime(context.Context, rpc.CheckPeer) (rpc.PeerDecision, uint64, error)
}

type tamperedReconnectAuthority struct{ reconnectRuntimeAuthority }

func (a tamperedReconnectAuthority) IdentityHelloWithRuntime(ctx context.Context, in rpc.IdentityHello) (rpc.IdentityHelloResult, error) {
	out, err := a.reconnectRuntimeAuthority.IdentityHelloWithRuntime(ctx, in)
	if err != nil {
		return rpc.IdentityHelloResult{}, err
	}
	raw, err := base64.RawURLEncoding.DecodeString(out.Hello)
	if err != nil {
		return rpc.IdentityHelloResult{}, err
	}
	// Alter only the transmitted generation. The authority signs its original Hello.
	raw[len(raw)-1] ^= 0x80
	out.Hello = base64.RawURLEncoding.EncodeToString(raw)
	return out, nil
}

type retiredReconnectObserver struct {
	reconnectRuntimeAuthority
	once     sync.Once
	rejected chan struct{}
}

func (a *retiredReconnectObserver) CheckPeerWithRuntime(ctx context.Context, in rpc.CheckPeer) (rpc.PeerDecision, uint64, error) {
	out, generation, err := a.reconnectRuntimeAuthority.CheckPeerWithRuntime(ctx, in)
	var rpcErr *rpc.Error
	if errors.As(err, &rpcErr) && rpcErr.Code == rpc.CodeInvalidState {
		a.once.Do(func() { close(a.rejected) })
	}
	return out, generation, err
}

func TestPairedPeerReopensWithHalfOpenSession(t *testing.T) {
	for _, sc := range []reconnectScenario{
		{name: "new-engine", reopen: true, checkRetired: true},
		{name: "resumed-engine"},
		{name: "same-generation", keepRunning: true},
		{name: "legacy-returning", reopen: true, legacyReturning: true},
		{name: "legacy-online", legacyOnline: true},
		{name: "unavailable-generation", reopen: true, badCounter: true},
		{name: "tampered-generation", reopen: true, tamper: true},
	} {
		t.Run(sc.name, func(t *testing.T) { testPairedPeerReopens(t, sc) })
	}
}

type reconnectScenario struct {
	name            string
	reopen          bool
	keepRunning     bool
	legacyReturning bool
	legacyOnline    bool
	tamper          bool
	badCounter      bool
	checkRetired    bool
}

func testPairedPeerReopens(t *testing.T, sc reconnectScenario) {
	t.Helper()
	type testPeer struct {
		node
		transport *reconnectTransport
		observer  *reconnectObserver
		backend   *reconnectBackend
	}
	openPeer := func(opts Options, network *fakeNet, tr *reconnectTransport) testPeer {
		observer := &reconnectObserver{
			incoming: make(chan struct{}),
			rejected: make(chan struct{}),
			timedOut: make(chan struct{}),
		}
		backend := &reconnectBackend{Plugin: tailcat.NewOn(tr)}
		backend.Observe(observer)
		opts.Plugins[0].Plugin = backend
		e, err := New(bg, opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.Close(bg) })
		return testPeer{node{e, network, opts.DataDir}, tr, observer, backend}
	}
	newPeer := func() testPeer {
		dir := t.TempDir()
		opts, network := newOpts(t, dir)
		tr := &reconnectTransport{fakeNet: network}
		t.Cleanup(func() {
			tr.mu.Lock()
			defer tr.mu.Unlock()
			for _, conn := range tr.held {
				_ = conn.Close()
			}
		})
		return openPeer(opts, network, tr)
	}

	online, returning := newPeer(), newPeer()
	if selfID(online.e) > selfID(returning.e) {
		online, returning = returning, online
	}
	if sc.legacyOnline {
		online.backend.useLegacyIdentity()
	}
	if sc.legacyReturning {
		returning.backend.useLegacyIdentity()
	}
	if sc.checkRetired {
		if err := returning.e.st.SetMeta(reconnectGenerationKey, binary.BigEndian.AppendUint64(nil, 1)); err != nil {
			t.Fatal(err)
		}
	}
	// Pin the initial connection to the preferred dialer. After suspension,
	// only the returning device can dial, so recovery must accept its session.
	returning.transport.blockDial.Store(true)
	start(t, online.node)
	start(t, returning.node)
	pairTwo(t, returning.node, online.node)
	online.transport.blockDial.Store(true)

	var reopened time.Time
	returning.transport.suppressFIN.Store(true)
	switch {
	case sc.keepRunning:
		// Only the socket is replaced. The Engine remains in the same run.
		returning.transport.mu.Lock()
		accepted := returning.transport.accepted
		returning.transport.mu.Unlock()
		if accepted == nil {
			t.Fatal("returning device has no incoming socket")
		}
		if err := accepted.Close(); err != nil {
			t.Fatal(err)
		}
		eventually(t, "returning device detected its socket failure", func() bool {
			return !linked(returning.node, online.node)
		})
	case sc.reopen:
		old := returning
		if err := old.e.Close(bg); err != nil {
			t.Fatal(err)
		}
		reopened = time.Now()
		opts := Options{DataDir: old.dir, Plugins: []api.PluginInstance{{Builtin: true}}}
		returning = openPeer(opts, old.net, old.transport)
		if sc.badCounter {
			if err := returning.e.st.SetMeta(reconnectGenerationKey, []byte("unavailable")); err != nil {
				t.Fatal(err)
			}
		}
		if sc.legacyReturning {
			returning.backend.useLegacyIdentity()
		}
		if sc.tamper {
			authority, ok := returning.backend.authority.(reconnectRuntimeAuthority)
			if !ok {
				t.Fatal("built-in authority lacks runtime generation support")
			}
			returning.backend.Plugin.SetPeerAuthority(tamperedReconnectAuthority{authority})
		}
	default:
		if err := returning.e.SetRuntimeState(bg, api.RuntimeSuspended); err != nil {
			t.Fatal(err)
		}
	}
	returning.transport.suppressFIN.Store(false)
	if !linked(online.node, returning.node) || linked(returning.node, online.node) {
		t.Fatal("expected only the online device to retain the old session")
	}

	returning.transport.blockDial.Store(false)
	if reopened.IsZero() {
		reopened = time.Now()
	}
	switch {
	case sc.keepRunning:
	case sc.reopen:
		start(t, returning.node)
	default:
		if err := returning.e.SetRuntimeState(bg, api.RuntimeActive); err != nil {
			t.Fatal(err)
		}
	}
	if sc.tamper {
		select {
		case <-online.observer.rejected:
		case <-online.observer.incoming:
			t.Fatal("online device accepted a tampered generation")
		case <-time.After(3 * time.Second):
			t.Fatal("online device did not reject the tampered generation")
		}
		if !linked(online.node, returning.node) || linked(returning.node, online.node) {
			t.Fatal("tampered generation changed the old session")
		}
		t.Log("tampered generation failed identity verification and left the old session in place")
		return
	}
	fallback := sc.keepRunning || sc.legacyOnline || sc.legacyReturning || sc.badCounter
	maxWait := 3 * time.Second // A new generation must beat the 4-second probe.
	if fallback {
		maxWait = 7 * time.Second
	}
	if sc.keepRunning {
		// The paused fixture dialer can also finish a scheduled retry.
		maxWait = 10 * time.Second
	}
	select {
	case <-online.observer.incoming:
	case <-time.After(time.Until(reopened.Add(maxWait))):
		t.Fatal("online device did not accept the returning device's authenticated session")
	}
	eventually(t, "both devices connected after reopening", func() bool {
		return connected(online.node, returning.node)
	})
	elapsed := time.Since(reopened)
	if fallback {
		select {
		case <-online.observer.timedOut:
		default:
			t.Fatal("connection replaced the old session without its fallback probe timing out")
		}
		if !online.observer.pongTimeout.Load() {
			t.Fatal("the fallback probe timed out without logging the pong wait")
		}
	}
	t.Logf("both devices reconnected automatically in %s", elapsed.Round(time.Millisecond))

	for i, peers := range [][2]testPeer{{returning, online}, {online, returning}} {
		from, to := peers[0], peers[1]
		text := []string{"Clipboard text from the returning device", "Clipboard text from the online device"}[i]
		id, err := submit(from.e, importText(t, from.e, text))
		if err != nil {
			t.Fatal(err)
		}
		op := waitSend(t, from.e, id)
		if op.Outcome != api.OutcomeSuccess || len(op.Targets) != 1 || op.Targets[0].State != api.TargetSent {
			t.Fatalf("send after reconnect: %+v", op)
		}
		eventually(t, "clipboard text after reconnect", func() bool {
			return (&remote{to.node}).text() == text
		})
	}
	t.Log("clipboard text reached both devices over the recovered session")
	if sc.checkRetired {
		testRetiredPeerGeneration(t, online.node, returning.node, online.backend)
	}
}

func testRetiredPeerGeneration(t *testing.T, online, returning node, backend *reconnectBackend) {
	t.Helper()
	current, err := returning.e.st.Meta(reconnectGenerationKey)
	if err != nil || len(current) != 8 {
		t.Fatalf("read current generation: bytes=%d, err=%v", len(current), err)
	}
	authority, ok := backend.authority.(reconnectRuntimeAuthority)
	if !ok {
		t.Fatal("built-in authority lacks runtime generation support")
	}
	observer := &retiredReconnectObserver{reconnectRuntimeAuthority: authority, rejected: make(chan struct{})}
	backend.Plugin.SetPeerAuthority(observer)

	// Lose the new socket normally, then present a correctly signed older
	// generation. The online device must remember it even with no live session.
	if err := returning.e.SetRuntimeState(bg, api.RuntimeSuspended); err != nil {
		t.Fatal(err)
	}
	eventually(t, "online device detects the clean disconnect", func() bool {
		return !linked(online, returning)
	})
	if err := returning.e.st.SetMeta(reconnectGenerationKey, binary.BigEndian.AppendUint64(nil, 1)); err != nil {
		t.Fatal(err)
	}
	if err := returning.e.SetRuntimeState(bg, api.RuntimeActive); err != nil {
		t.Fatal(err)
	}
	select {
	case <-observer.rejected:
	case <-time.After(4 * time.Second):
		t.Fatal("a verified older generation did not reach the rejection path")
	}
	if linked(online, returning) || linked(returning, online) {
		t.Fatal("a verified older generation established a session")
	}

	if err := returning.e.SetRuntimeState(bg, api.RuntimeSuspended); err != nil {
		t.Fatal(err)
	}
	if err := returning.e.st.SetMeta(reconnectGenerationKey, current); err != nil {
		t.Fatal(err)
	}
	if err := returning.e.SetRuntimeState(bg, api.RuntimeActive); err != nil {
		t.Fatal(err)
	}
	eventually(t, "device with a newer generation reconnects", func() bool { return connected(online, returning) })
	t.Log("retired generation was rejected after disconnect and a newer generation reconnected")
}
