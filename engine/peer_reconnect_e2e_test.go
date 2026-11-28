package engine

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/syncdiag"
)

type reconnectObserver struct {
	once     sync.Once
	incoming chan struct{}
}

func (*reconnectObserver) SyncEpoch() uint64          { return 0 }
func (*reconnectObserver) RecordSync(syncdiag.Record) {}
func (*reconnectObserver) WakeSync()                  {}
func (o *reconnectObserver) LogSyncConnection(r syncdiag.Record) {
	if r.Phase == "session_publish" && r.Direction == "incoming" && r.Result == "succeeded" {
		o.once.Do(func() { close(o.incoming) })
	}
}

type reconnectTransport struct {
	*fakeNet
	blockDial   atomic.Bool
	suppressFIN atomic.Bool
	mu          sync.Mutex
	held        []net.Conn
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
	return &reconnectConn{Conn: conn, transport: ln.transport}, nil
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

func TestPairedPeerReopensWithHalfOpenSession(t *testing.T) {
	type testPeer struct {
		node
		transport *reconnectTransport
		incoming  <-chan struct{}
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
		observer := &reconnectObserver{incoming: make(chan struct{})}
		backend := tailcat.NewOn(tr)
		backend.Observe(observer)
		opts.Plugins[0].Plugin = backend
		e, err := New(bg, opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.Close(bg) })
		return testPeer{node{e, network, dir}, tr, observer.incoming}
	}

	online, returning := newPeer(), newPeer()
	if selfID(online.e) > selfID(returning.e) {
		online, returning = returning, online
	}
	// Pin the initial connection to the preferred dialer. After suspension,
	// only the returning device can dial, so recovery must accept its session.
	returning.transport.blockDial.Store(true)
	start(t, online.node)
	start(t, returning.node)
	pairTwo(t, returning.node, online.node)
	online.transport.blockDial.Store(true)

	returning.transport.suppressFIN.Store(true)
	if err := returning.e.SetRuntimeState(bg, RuntimeSuspended); err != nil {
		t.Fatal(err)
	}
	returning.transport.suppressFIN.Store(false)
	if !linked(online.node, returning.node) || linked(returning.node, online.node) {
		t.Fatal("expected only the online device to retain the old session")
	}

	returning.transport.blockDial.Store(false)
	reopened := time.Now()
	if err := returning.e.SetRuntimeState(bg, RuntimeActive); err != nil {
		t.Fatal(err)
	}
	// Bound the default 4-second probe plus publication of the fresh session.
	select {
	case <-online.incoming:
	case <-time.After(7 * time.Second):
		t.Fatal("online device did not accept the returning device's authenticated session")
	}
	eventually(t, "both devices connected after reopening", func() bool {
		return connected(online.node, returning.node)
	})
	t.Logf("both devices reconnected automatically in %s", time.Since(reopened).Round(time.Millisecond))

	for i, peers := range [][2]testPeer{{returning, online}, {online, returning}} {
		from, to := peers[0], peers[1]
		text := []string{"Clipboard text from the returning device", "Clipboard text from the online device"}[i]
		id, err := submit(from.e, importText(t, from.e, text))
		if err != nil {
			t.Fatal(err)
		}
		op := waitSend(t, from.e, id)
		if op.Outcome != OutcomeSuccess || len(op.Targets) != 1 || op.Targets[0].State != TargetSent {
			t.Fatalf("send after reconnect: %+v", op)
		}
		eventually(t, "clipboard text after reconnect", func() bool {
			return (&remote{to.node}).text() == text
		})
	}
	t.Log("clipboard text reached both devices over the recovered session")
}
