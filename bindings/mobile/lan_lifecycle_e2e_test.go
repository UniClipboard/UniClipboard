package mobile

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
)

// Control only host callbacks. Use real local listeners, TLS and Engine keys.
// A denial must not spin. An old native operation must never deliver into a
// resumed generation. A multicast-only failure must not close unicast.
type browserProbe struct {
	starts, stops atomic.Int32
	sinks         chan *LANBrowseSink
}

func (b *browserProbe) Browse(_ string, s *LANBrowseSink) LANBrowseOperation {
	if b.starts.Add(1) == 1 {
		return nil
	}
	b.sinks <- s
	return b
}
func (b *browserProbe) Stop() { b.stops.Add(1) }

func TestLANMobileLifecycleEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires a private LAN")
	}
	ctx, stop := context.WithTimeout(t.Context(), 12*time.Second)
	defer stop()
	probe := &browserProbe{sinks: make(chan *LANBrowseSink, 1)}
	RegisterLANBrowser(probe)
	defer RegisterLANBrowser(nil)
	makePeer := func(v byte) (*landirect.PeerEndpoint, *identity.Identity) {
		key, e := identity.FromSeed(bytes.Repeat([]byte{v}, 32))
		if e != nil {
			t.Fatal("fixture identity")
		}
		ep, e := landirect.NewPeerEndpoint(key)
		if e != nil {
			t.Fatal("listener unavailable")
		}
		t.Cleanup(func() { _ = ep.Close() })
		return ep, key
	}
	left, a := makePeer(7)
	right, b := makePeer(8)
	addr := netip.MustParseAddrPort(right.Addrs()[0])
	arrivals := make(chan landirect.NativeService, 4)
	emit := func(e landirect.NativeService) { arrivals <- e }
	if e := landirect.BrowseNative(ctx, "wifi", emit); !errors.Is(e, landirect.ErrEndpointUnavailable) || probe.starts.Load() != 1 {
		t.Fatal("permission denial retried")
	}
	right.Serve(func() landirect.PeerAccess { return landirect.PeerAccess{Trusted: [][]byte{a.Public()}} }, func(c *landirect.PeerConn) { <-ctx.Done() })
	var previous *LANBrowseSink
	const label = "0123456789abcdef0123456789abcdef"
	found := func(s *LANBrowseSink) { s.Found(label, addr.Addr().String(), int(addr.Port()), false, 120) }
	for i := range 8 {
		run, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- landirect.BrowseNative(run, "wifi", emit) }()
		var sink *LANBrowseSink
		select {
		case sink = <-probe.sinks:
		case <-ctx.Done():
			cancel()
			t.Fatal("host did not start")
		}
		if previous != nil {
			found(previous)
			previous.Lost(label)
		}
		if len(arrivals) != 0 {
			cancel()
			t.Fatal("retired generation delivered")
		}
		found(sink)
		var e landirect.NativeService
		select {
		case e = <-arrivals:
		case <-ctx.Done():
			cancel()
			t.Fatal("missing service")
		}
		if e.Address != addr || e.Instance != label || e.Pairing {
			cancel()
			t.Fatal("wrong endpoint")
		}
		sink.Lost(label)
		select {
		case lost := <-arrivals:
			if !lost.Lost || lost.Instance != label {
				cancel()
				t.Fatal("bad withdrawal")
			}
		case <-ctx.Done():
			cancel()
			t.Fatal("missing withdrawal")
		}
		expected := landirect.ErrEndpointUnavailable
		if i == 0 {
			sink.Failed(-65570, true)
			sink.Unavailable() // A late callback must not overwrite the first error.
			expected = os.ErrPermission
		} else if i%2 == 0 {
			sink.Unavailable()
		} else {
			expected = context.Canceled
			cancel()
		}
		err := <-done
		cancel()
		if i == 0 {
			native, ok := errors.AsType[*landirect.NativeDiscoveryError](err)
			if !ok || native.Code != -65570 {
				t.Fatal("native status lost")
			}
		}
		if !errors.Is(err, expected) || int(probe.stops.Load()) != i+1 {
			t.Fatal("native operation leaked")
		}
		previous = sink
		c, err := left.Dial(ctx, []string{addr.String()}, landirect.PeerAccess{Trusted: [][]byte{b.Public()}})
		if err != nil {
			t.Fatal("permitted unicast unavailable")
		}
		_ = c.Close()
	}
	if probe.starts.Load() != 9 {
		t.Fatal("unsolicited retry")
	}
	t.Log("controlled_host=true denied=1 unavailable=4 native_code_preserved=true canceled=4 stale_events=0 operations_stopped=8 unicast_proofs=8")
}
