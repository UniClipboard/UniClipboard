package discovery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
)

type matrixFeed chan func(Event)

func (f matrixFeed) Run(ctx context.Context, send func(Event)) error {
	f <- send
	<-ctx.Done()
	return ctx.Err()
}
func matrixSource(t *testing.T, l *Link) func(Event) {
	t.Helper()
	f := make(matrixFeed, 1)
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	go func() { done <- l.Run(ctx, f) }()
	t.Cleanup(func() {
		cancel()
		select {
		case e := <-done:
			if !errors.Is(e, context.Canceled) && !errors.Is(e, context.DeadlineExceeded) {
				t.Error("source exit")
			}
		case <-time.After(time.Second):
			t.Error("worker leaked")
		}
	})
	select {
	case send := <-f:
		return send
	case <-time.After(time.Second):
		t.Fatal("missing source")
		return nil
	}
}
func matrixEndpoint(t *testing.T, seed byte) (*landirect.PeerEndpoint, *identity.Identity) {
	t.Helper()
	id, e := identity.FromSeed(bytes.Repeat([]byte{seed}, 32))
	if e != nil {
		t.Fatal(e)
	}
	ep, e := landirect.NewPeerEndpoint(id)
	if e != nil {
		t.Fatal("no LAN endpoint")
	}
	t.Cleanup(func() { _ = ep.Close() })
	return ep, id
}

func TestLANObservationMatrixEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires local endpoints")
	}
	a, ka := matrixEndpoint(t, 1)
	b, kb := matrixEndpoint(t, 2)
	addr := netip.MustParseAddrPort(b.Addrs()[0])
	prefix := netip.PrefixFrom(addr.Addr(), addr.Addr().BitLen())
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	access := landirect.PeerAccess{Trusted: [][]byte{kb.Public()}}
	var attempts atomic.Int32
	entered, release := make(chan struct{}, 1), make(chan struct{})
	b.Serve(func() landirect.PeerAccess {
		if attempts.Add(1) == 1 {
			entered <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return landirect.PeerAccess{Trusted: [][]byte{ka.Public()}}
	}, func(c *landirect.PeerConn) { <-ctx.Done() })
	event := Event{Address: addr, Handle: "listener", ExpectedID: kb.DeviceID(), Expires: time.Now().Add(time.Minute)}
	for _, reverse := range []bool{false, true} {
		for _, expire := range []bool{false, true} {
			l := New(ctx, prefix)
			f, g := matrixSource(t, l), matrixSource(t, l)
			f(event)
			g(event)
			stale := l.Hints()[0]
			if reverse {
				f, g = g, f
			}
			drop := func(send func(Event)) {
				e := event
				if expire {
					e.Expires = time.Now().Add(30 * time.Millisecond)
					send(e)
					time.Sleep(40 * time.Millisecond)
				} else {
					e.Withdraw = true
					send(e)
				}
			}
			drop(f)
			if len(l.Hints()) != 1 {
				t.Fatal("remaining source lost")
			}
			drop(g)
			if len(l.Hints()) != 0 {
				t.Fatal("stale source retained")
			}
			if c, e := stale.Dial(ctx, a, access); e == nil {
				_ = c.Close()
				t.Fatal("stale dial")
			}
		}
	}
	if attempts.Load() != 0 {
		t.Fatal("expired observations reached network")
	}
	gen, retire := context.WithCancel(ctx)
	defer retire()
	retired := event
	if os.Getenv("UNIC_MDNS_CHANGE_IP") == "1" {
		for _, raw := range b.Addrs() {
			next := netip.MustParseAddrPort(raw)
			if next.Addr() != addr.Addr() {
				retired.Address = next
				break
			}
		}
		if retired.Address == addr {
			t.Fatal("second interface unavailable")
		}
		t.Log("concurrent_local_addresses=2")
	}
	ip := retired.Address.Addr()
	dead, live := New(gen, netip.PrefixFrom(ip, ip.BitLen())), New(ctx, prefix)
	late := matrixSource(t, dead)
	late(retired)
	old := dead.Hints()[0]
	moved := retired
	moved.Address = netip.AddrPortFrom(ip, 1234)
	late(moved)
	if len(dead.Hints()) != 1 || dead.Hints()[0].Address != moved.Address {
		t.Fatal("move retained old listener")
	}
	if c, e := old.Dial(ctx, a, access); e == nil {
		_ = c.Close()
		t.Fatal("replaced address eligible")
	}
	moved.Address = netip.MustParseAddrPort("192.0.2.1:1234")
	late(moved)
	if len(dead.Hints()) != 0 {
		t.Fatal("off-link listener eligible")
	}
	f, g := matrixSource(t, live), matrixSource(t, live)
	f(event)
	chosen := live.Hints()[0]
	g(event)
	late(retired)
	retire()
	late(retired)
	if len(dead.Hints()) != 0 || len(live.Hints()) != 1 {
		t.Fatal("link cancellation crossed generations")
	}
	result := make(chan *landirect.PeerConn, 1)
	go func() { c, _ := chosen.Dial(ctx, a, access); result <- c }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("handshake stalled")
	}
	f(Event{Handle: event.Handle, Withdraw: true})
	if c, e := live.Hints()[0].Dial(ctx, a, access); e == nil {
		_ = c.Close()
		t.Fatal("duplicate dial")
	}
	close(release)
	c := <-result
	if c == nil || attempts.Load() != 1 {
		t.Fatal("surviving source did not preserve the one paired handshake")
	}
	_ = c.Close()
	t.Log("withdrawal_orders=2 expiry_orders=2 stale_dials=0 concurrent_dials=1 live_generation=preserved")
}

func TestLANRecognitionPressureEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires local endpoints")
	}
	a, ka := matrixEndpoint(t, 3)
	b, kb := matrixEndpoint(t, 4)
	addr := netip.MustParseAddrPort(b.Addrs()[0])
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	defer cancel()
	l := New(ctx, netip.PrefixFrom(addr.Addr(), addr.Addr().BitLen()))
	emit := matrixSource(t, l)
	var attempts atomic.Int32
	var ok atomic.Bool
	secret := landirect.RecognitionSecret(bytes.Repeat([]byte{1}, 32))
	b.Serve(func() landirect.PeerAccess {
		attempts.Add(1)
		key := secret
		if !ok.Load() {
			key[0] ^= 1
		}
		return landirect.PeerAccess{Recognize: []landirect.Relationship{{Public: ka.Public(), Secret: key}}}
	}, func(c *landirect.PeerConn) { <-ctx.Done() })
	access := landirect.PeerAccess{Recognize: []landirect.Relationship{{Public: kb.Public(), Secret: secret}}}
	e := Event{Address: addr, Handle: "0", Expires: time.Now().Add(1100 * time.Millisecond)}
	for i := range 1024 {
		e.Handle = fmt.Sprint(i)
		e.Instance = fmt.Sprintf("%032x", i)
		emit(e)
	}
	l.mu.Lock()
	peak := len(l.hints)
	l.mu.Unlock()
	if peak != 64 || len(l.Hints()) != 1 {
		t.Fatal("candidate bound")
	}
	result := make(chan *landirect.PeerConn, 1)
	go func() { c, _ := l.Reconnect(ctx, a, access); result <- c }()
	for range 20 {
		e.Handle = "0"
		e.Instance = fmt.Sprintf("%032x", 0)
		emit(e)
		time.Sleep(30 * time.Millisecond)
	}
	if attempts.Load() != 1 {
		t.Fatal("repeated negative proof")
	}
	time.Sleep(600 * time.Millisecond)
	ok.Store(true)
	e.Expires = time.Now().Add(5 * time.Second)
	emit(e)
	c := <-result
	if c == nil || attempts.Load() != 2 {
		t.Fatal("new observation did not recover")
	}
	_ = c.Close()
	t.Logf("events=1024 peak=%d endpoints=1 negative_attempts=1 after_expiry=1", peak)
}

func TestLANListenerRecoveryEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires local endpoints")
	}
	a, ka := matrixEndpoint(t, 5)
	b, kb := matrixEndpoint(t, 6)
	addr := netip.MustParseAddrPort(b.Addrs()[0])
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	l := New(ctx, netip.PrefixFrom(addr.Addr(), addr.Addr().BitLen()))
	emit := matrixSource(t, l)
	// The local listener has not started serving yet. It receives no refresh.
	secret := landirect.RecognitionSecret(bytes.Repeat([]byte{2}, 32))
	emit(Event{Address: addr, Handle: "delayed", Expires: time.Now().Add(time.Minute)})
	then := time.Now()
	time.AfterFunc(landirect.DialTimeout+100*time.Millisecond, func() {
		b.Serve(func() landirect.PeerAccess {
			return landirect.PeerAccess{Recognize: []landirect.Relationship{{Public: ka.Public(), Secret: secret}}}
		}, func(c *landirect.PeerConn) { <-ctx.Done() })
	})
	c, e := l.Reconnect(ctx, a, landirect.PeerAccess{Recognize: []landirect.Relationship{{Public: kb.Public(), Secret: secret}}})
	if e != nil {
		t.Fatal("listener recovered but scan waited for another event")
	}
	_ = c.Close()
	t.Logf("refreshes=0 recovered_ms=%d", time.Since(then).Milliseconds())
}
