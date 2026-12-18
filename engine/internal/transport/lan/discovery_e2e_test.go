package lan

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/internal/transport/lan/discovery"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/wire"
)

type hintFeed chan func(discovery.Event)

func (f hintFeed) Run(ctx context.Context, publish func(discovery.Event)) error {
	f <- publish
	<-ctx.Done()
	return ctx.Err()
}

// Exercise independent source lifetimes around the same bilateral transfer.
func discoverFixture(ctx context.Context, t *testing.T, a, b *approvalPeer, access landirect.PeerAccess) *landirect.PeerConn {
	if os.Getenv("UNIC_MDNS_E2E") == "1" {
		return browseFixture(ctx, t, a, b, access)
	}
	t.Helper()
	addr := netip.MustParseAddrPort(b.endpoint.Addrs()[0])
	network, stop := context.WithCancel(ctx)
	defer stop()
	link := discovery.New(ctx, netip.PrefixFrom(addr.Addr(), addr.Addr().BitLen()))
	start := func() func(discovery.Event) {
		f := make(hintFeed, 1)
		done := make(chan struct{})
		go func() { defer close(done); _ = link.Run(network, f) }()
		t.Cleanup(func() { <-done })
		return <-f
	}
	first, second := start(), start()
	event := discovery.Event{Handle: "same", Instance: "11111111111111111111111111111111", Address: addr, Expires: time.Now().Add(time.Minute)}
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
	if len(link.Hints()) != 1 {
		t.Fatal("duplicate target")
	}
	conflict := event
	conflict.ExpectedID = a.key.DeviceID()
	first(conflict)
	if _, err := link.Hints()[0].Dial(ctx, a.endpoint, access); err == nil {
		t.Fatal("conflicting expected identities bypassed")
	}
	first(discovery.Event{Handle: "same", Withdraw: true})
	if len(link.Hints()) != 1 {
		t.Fatal("withdrawal removed sibling")
	}
	event.Expires = time.Now().Add(-time.Second)
	second(event)
	if len(link.Hints()) != 0 {
		t.Fatal("expired hint survived")
	}
	// Supply the only remaining endpoint through a controlled native browser.
	// Retire the generation before using the authenticated connection.
	callback := make(chan func(landirect.NativeService), 1)
	landirect.RegisterNativeBrowser(func(run context.Context, iface string, emit func(landirect.NativeService)) error {
		if iface != "fixture" {
			return landirect.ErrEndpointUnavailable
		}
		callback <- emit
		<-run.Done()
		return run.Err()
	})
	defer landirect.RegisterNativeBrowser(nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = link.Run(network, discovery.Native{Interface: "fixture"})
	}()
	var emit func(landirect.NativeService)
	select {
	case emit = <-callback:
	case <-done:
		t.Fatal("native browser unavailable")
	case <-ctx.Done():
		t.Fatal("native browser timeout")
	}
	service := landirect.NativeService{Instance: event.Instance, Address: addr, Lifetime: time.Minute, Pairing: true}
	emit(service)
	if len(link.Hints()) != 1 {
		t.Fatal("native discovery missing")
	}
	c, err := link.Hints()[0].Dial(ctx, a.endpoint, access)
	if err != nil {
		t.Fatal(err)
	}
	emit(landirect.NativeService{Instance: event.Instance, Lost: true})
	if len(link.Hints()) != 0 {
		t.Fatal("native withdrawal ignored")
	}
	stop()
	<-done
	emit(service)
	event.Expires = time.Now().Add(time.Minute)
	first(event)
	if len(link.Hints()) != 0 {
		t.Fatal("retired network accepted callback")
	}
	t.Log("sources=3 native=controlled stale_selection=blocked conflicting_identity=blocked live_hints_after_setup=0")
	return c
}

func mdnsFixtureEndpoint(t *testing.T, p *approvalPeer) netip.AddrPort {
	t.Helper()
	if p.advertised.IsValid() {
		return p.advertised
	}
	// The isolated multicast adapter requires IPv4. Listener enumeration
	// follows the OS and may start with an IPv6 ULA.
	listeners := p.endpoint.Addrs()
	var addr netip.AddrPort
	for _, raw := range listeners {
		a := netip.MustParseAddrPort(raw)
		if a.Addr().Is4() {
			addr = a
			break
		}
	}
	t.Logf("first_ipv4=%t selected_ipv4=%t", netip.MustParseAddrPort(listeners[0]).Addr().Is4(), addr.IsValid())
	if !addr.IsValid() {
		t.Fatal("no eligible IPv4 listener")
	}
	return addr
}

func browseFixture(ctx context.Context, t *testing.T, a, b *approvalPeer, access landirect.PeerAccess) *landirect.PeerConn {
	t.Helper()
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal("missing interfaces")
	}
	var loop *net.Interface
	for i := range interfaces {
		if interfaces[i].Flags&net.FlagLoopback != 0 {
			loop = &interfaces[i]
			break
		}
	}
	if loop == nil {
		t.Fatal("no isolated loopback")
	}
	run, stop := context.WithCancel(ctx)
	defer stop()
	start := func(p *approvalPeer) (*discovery.Link, *discovery.MDNS) {
		addr := mdnsFixtureEndpoint(t, p)
		l := discovery.New(ctx, netip.PrefixFrom(addr.Addr(), addr.Addr().BitLen()))
		m := &discovery.MDNS{Interface: loop, Endpoint: addr, PairUntil: access.PairUntil, Authorized: len(access.Trusted)+len(access.Recognize) > 0}
		done := make(chan error, 2)
		go func() { done <- l.Advertise(run, m) }()
		go func() { done <- l.Run(run, m) }()
		t.Cleanup(func() {
			for range 2 {
				if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
					t.Error("source stopped unexpectedly")
				}
			}
		})
		return l, m
	}
	begin := time.Now()
	left, lm := start(a)
	if os.Getenv("UNIC_MDNS_STAGGER") == "1" {
		// Deliberately miss the first multicast announcement.
		time.Sleep(100 * time.Millisecond)
	}
	secondStart := time.Now()
	right, rm := start(b)
	deadline := time.After(5 * time.Second)
	for {
		x, y := left.Hints(), right.Hints()
		if len(x) == 1 && len(y) == 1 {
			t.Logf("discovery_us=%d second_start_us=%d", time.Since(begin).Microseconds(), secondStart.Sub(begin).Microseconds())
			if x[0].Handle != rm.Instance() || y[0].Handle != lm.Instance() {
				t.Fatal("wrong anonymous instance")
			}
			if len(access.Recognize) > 0 && os.Getenv("UNIC_DUAL_SOURCE_E2E") == "1" {
				withTailcatHint(ctx, t, left, b, x[0])
			}
			if !access.PairUntil.IsZero() {
				verifyNearby(ctx, t, left, x[0], rm.Instance(), a, access)
			}
			if len(access.Recognize) > 0 {
				bad := a.service.RecognitionAccess()
				bad.Recognize[0].Secret[0] ^= 1
				if _, err := x[0].Dial(ctx, a.endpoint, bad); err == nil {
					t.Fatal("unrelated grant recognized")
				}
				t.Log("cold_start=true wrong_grant=blocked preselected_keys=0")
				c, e := left.Reconnect(ctx, a.endpoint, access)
				if e != nil {
					t.Fatal(e)
				}
				return c
			}
			c, e := x[0].Dial(ctx, a.endpoint, access)
			if e != nil {
				t.Fatal(e)
			}
			t.Log("mdns_loopback=true discovered=2")
			return c
		}
		select {
		case <-left.Changed():
		case <-right.Changed():
		case <-deadline:
			t.Fatalf("discovery timeout left=%d right=%d", len(x), len(y))
		}
	}
}

func verifyNearby(ctx context.Context, t *testing.T, l *discovery.Link, h discovery.Hint, instance string, a *approvalPeer, access landirect.PeerAccess) {
	t.Helper()
	if got := discovery.Label(h.Instance); len(got) != 4 || got != discovery.Label(instance) {
		t.Fatal("label mismatch")
	}
	feed := make(hintFeed, 1)
	done := make(chan struct{})
	go func() { defer close(done); _ = l.Run(ctx, feed) }()
	t.Cleanup(func() { <-done })
	send := <-feed
	duplicate := h.Event
	duplicate.Handle = "duplicate"
	duplicate.Instance = instance[:8] + "111111111111111111111111"
	send(duplicate)
	if _, err := h.Dial(ctx, a.endpoint, access); err == nil {
		t.Fatal("ambiguous selection dialed")
	}
	send(discovery.Event{Handle: "duplicate", Withdraw: true})
	t.Log("matching_label=true ambiguous_selection=blocked")
}

func withTailcatHint(ctx context.Context, t *testing.T, l *discovery.Link, b *approvalPeer, h discovery.Hint) {
	t.Helper()
	frames := make(chan wire.LANEndpoint)
	source, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = l.Run(source, discovery.Tailcat{Peer: b.key.DeviceID(), Frames: frames})
	}()
	t.Cleanup(func() { cancel(); <-done })
	frame := wire.LANEndpoint{T: wire.LANEndpointAnnouncement, V: wire.Version, Addrs: []string{h.Address.String()}, CertFP: b.endpoint.Fingerprint(), ExpiresAtMS: time.Now().Add(time.Minute).UnixMilli()}
	if !frame.Valid() {
		t.Fatal("invalid introduction")
	}
	// A second synchronous send confirms processing of the first frame.
	for range 2 {
		select {
		case frames <- frame:
		case <-ctx.Done():
			t.Fatal("missing source")
		}
	}
	if len(l.Hints()) != 1 {
		t.Fatal("double target")
	}
	t.Log("sources=2 targets=1")
}
