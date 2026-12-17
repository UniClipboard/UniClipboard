package lan

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/internal/transport/lan/discovery"
	"github.com/uniclipboard/unic/internal/landirect"
)

type hintFeed chan func(discovery.Event)

func (f hintFeed) Run(ctx context.Context, publish func(discovery.Event)) error {
	f <- publish
	<-ctx.Done()
	return ctx.Err()
}

// Exercise independent source lifetimes around the same bilateral transfer.
func discoverFixture(ctx context.Context, t *testing.T, a, b *approvalPeer, access landirect.PeerAccess) *landirect.PeerConn {
	t.Helper()
	addr := netip.MustParseAddrPort(b.endpoint.Addrs()[0])
	network, stop := context.WithCancel(ctx)
	defer stop()
	link := discovery.New(network, netip.PrefixFrom(addr.Addr(), addr.Addr().BitLen()))
	start := func() func(discovery.Event) {
		f := make(hintFeed, 1)
		done := make(chan struct{})
		go func() { defer close(done); _ = link.Run(network, f) }()
		t.Cleanup(func() { <-done })
		return <-f
	}
	first, second := start(), start()
	event := discovery.Event{Handle: "same", Address: addr, Expires: time.Now().Add(time.Minute)}
	first(event)
	first(event)
	if len(link.Hints()) != 1 {
		t.Fatal("refresh duplicated observation")
	}
	old := link.Hints()[0]
	moved := event
	moved.Address = netip.MustParseAddrPort("192.0.2.1:1")
	first(moved)
	if len(link.Hints()) != 0 {
		t.Fatal("off-link replacement kept old address")
	}
	first(event)
	if _, err := old.Dial(ctx, a.endpoint, access); err == nil {
		t.Fatal("revived stale selection")
	}
	event.ExpectedID = b.key.DeviceID()
	second(event)
	if len(link.Hints()) != 2 {
		t.Fatal("lost independent source")
	}
	first(discovery.Event{Handle: "same", Withdraw: true})
	if len(link.Hints()) != 1 {
		t.Fatal("withdrawal removed sibling")
	}
	c, err := link.Hints()[0].Dial(ctx, a.endpoint, access)
	if err != nil {
		t.Fatal(err)
	}
	event.Expires = time.Now().Add(-time.Second)
	second(event)
	if len(link.Hints()) != 0 {
		t.Fatal("expired hint survived")
	}
	stop()
	event.Expires = time.Now().Add(time.Minute)
	first(event)
	if len(link.Hints()) != 0 {
		t.Fatal("retired network accepted callback")
	}
	t.Log("sources=2 stale_dials=0 live_hints_after_setup=0")
	return c
}
