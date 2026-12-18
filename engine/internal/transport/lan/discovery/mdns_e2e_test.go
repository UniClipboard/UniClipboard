package discovery

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"slices"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

// Inspect only packets sent by the isolated loopback fixture. Keep names and
// addresses out of the receipt, including when a record has the wrong shape.
func TestLANAdvertisementEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_MDNS_E2E") != "1" {
		t.Skip("requires multicast loopback")
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal("no interfaces")
	}
	i := slices.IndexFunc(ifaces, func(n net.Interface) bool { return n.Flags&net.FlagLoopback != 0 && n.Flags&net.FlagUp != 0 })
	if i < 0 {
		t.Fatal("no loopback")
	}
	loop := &ifaces[i]
	socket, err := net.ListenMulticastUDP("udp4", loop, &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353})
	if err != nil {
		t.Fatal("multicast listener unavailable")
	}
	defer func() { _ = socket.Close() }()
	pc := ipv4.NewPacketConn(socket)
	if pc.SetControlMessage(ipv4.FlagInterface, true) != nil {
		t.Fatal("missing interface metadata")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	endpoint := netip.MustParseAddrPort("192.0.2.1:42318")
	source := &MDNS{Interface: loop, Endpoint: endpoint, Authorized: true, PairUntil: time.Now().Add(2 * time.Second)}
	done := make(chan error, 1)
	go func() { done <- New(ctx, netip.PrefixFrom(endpoint.Addr(), 32)).Advertise(ctx, source) }()
	if socket.SetReadDeadline(time.Now().Add(5*time.Second)) != nil {
		t.Fatal("cannot bound observation")
	}
	var raw [1500]byte
	var previous, host string
	var messages, size, refreshes int
	start := time.Now()
	for messages < 4 {
		n, cm, _, err := pc.ReadFrom(raw[:])
		if err != nil {
			t.Fatalf("incomplete multicast lifecycle after %d records", messages)
		}
		if cm == nil || cm.IfIndex != loop.Index {
			continue
		}
		var msg dnsmessage.Message
		if msg.Unpack(raw[:n]) != nil || !msg.Response || len(msg.Answers) != 1 || msg.Answers[0].Header.Name.String() != service {
			continue
		}
		// Other isolated tests can share the loopback multicast group.
		if len(msg.Additionals) == 3 {
			if a, ok := msg.Additionals[2].Body.(*dnsmessage.AResource); ok && a.A != endpoint.Addr().As4() {
				continue
			}
		}
		e, ok := readBundle(&msg, "")
		if !ok || len(msg.Additionals) != 3 || len(msg.Authorities) != 0 || len(msg.Questions) != 0 {
			t.Fatal("unexpected service records")
		}
		srv, ok := msg.Additionals[0].Body.(*dnsmessage.SRVResource)
		if !ok {
			t.Fatal("missing service target")
		}
		name := opaque(srv.Target, "local.")
		if name == "" || name == e.Handle {
			t.Fatal("non-opaque or shared target")
		}
		txt, ok := msg.Additionals[1].Body.(*dnsmessage.TXTResource)
		flag := "p=1"
		if messages >= 2 {
			flag = "p=0"
		}
		if !ok || !slices.Equal(txt.TXT, []string{"v=1", flag}) {
			t.Fatal("unexpected metadata")
		}
		size += n
		if messages%2 == 1 && !e.Withdraw {
			// A looped-back PTR question can trigger a refresh before the goodbye.
			if e.Handle != previous || host != name || e.Address != endpoint {
				t.Fatal("refresh changed endpoint")
			}
			refreshes++
			t.Logf("refresh_ms=%d", time.Since(start).Milliseconds())
			continue
		}
		if messages%2 == 0 {
			if e.Withdraw || e.Address != endpoint || previous == e.Handle || host == name || (messages == 0 && e.Instance == "") || (messages == 2 && e.Instance != "") {
				t.Fatal("incorrect pairing transition")
			}
			previous, host = e.Handle, name
			if messages == 2 {
				cancel()
			}
		} else if !e.Withdraw || previous != e.Handle || host != name {
			t.Fatal("incorrect withdrawal")
		}
		messages++
	}
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal("unexpected source shutdown")
		}
	case <-time.After(time.Second):
		t.Fatal("browser did not stop")
	}
	if source.Instance() != "" {
		t.Fatal("retained instance")
	}
	t.Logf("loopback=true announcements=2 withdrawals=2 refreshes=%d response_bytes=%d host_rotated=true instance_rotated=true pairing_closed=true", refreshes, size)
}

// Exercise both ownership directions using real multicast. Retire a link
// while both sockets are blocked in a read.
func TestLANMDNSLifecycleEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_MDNS_E2E") != "1" {
		t.Skip("requires multicast loopback")
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal("missing interfaces")
	}
	i := slices.IndexFunc(ifaces, func(n net.Interface) bool { return n.Flags&net.FlagLoopback != 0 && n.Flags&net.FlagUp != 0 })
	if i < 0 {
		t.Fatal("no loopback")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	gen, retire := context.WithCancel(ctx)
	defer retire()
	endpoint := netip.MustParseAddrPort("192.168.23.53:42318")
	link := New(gen, netip.PrefixFrom(endpoint.Addr(), 32))
	m := &MDNS{Interface: &ifaces[i], Endpoint: endpoint}
	if link.Advertise(ctx, m) != nil || link.Run(ctx, m) != nil || m.Instance() != "" {
		t.Fatal("ineligible discovery")
	}
	m.PairUntil = time.Now().Add(500 * time.Millisecond)
	start := func(parent context.Context, advertise bool, source *MDNS) <-chan error {
		ch := make(chan error, 1)
		go func() {
			if advertise {
				ch <- link.Advertise(parent, source)
			} else {
				ch <- link.Run(parent, source)
			}
		}()
		return ch
	}
	join := func(ch <-chan error) {
		t.Helper()
		select {
		case e := <-ch:
			if e != nil && !errors.Is(e, context.Canceled) {
				t.Fatal("unexpected discovery failure")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("operation did not stop")
		}
	}
	pairAd, pairBrowse := start(ctx, true, m), start(ctx, false, m)
	join(pairAd)
	join(pairBrowse)
	if m.Instance() != "" || len(link.Hints()) > 0 {
		t.Fatal("pair window leaked")
	}
	m.Authorized = true
	ad, stopAd := context.WithCancel(ctx)
	defer stopAd()
	advertising := start(ad, true, m)
	for m.Instance() == "" && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	id := m.Instance()
	if id == "" {
		t.Fatal("advertisement missing")
	}
	observer := &MDNS{Interface: &ifaces[i], Authorized: true}
	wait := func(count int) {
		t.Helper()
		for len(link.Hints()) != count {
			select {
			case <-link.Changed():
			case <-ctx.Done():
				t.Fatal("unexpected observation count")
			}
		}
	}
	run, pause := context.WithCancel(ctx)
	defer pause()
	browsing := start(run, false, observer)
	wait(1)
	pause()
	join(browsing)
	wait(0)
	if m.Instance() != id {
		t.Fatal("browse cancellation rotated advertiser")
	}
	browsing = start(ctx, false, observer)
	wait(1)
	stopAd()
	join(advertising)
	wait(0)
	advertising = start(ctx, true, m)
	wait(1)
	if m.Instance() == id {
		t.Fatal("reused instance")
	}
	retire()
	join(advertising)
	join(browsing)
	if len(link.Hints()) != 0 || m.Instance() != "" {
		t.Fatal("generation leaked")
	}
	t.Log("pair_expired=true browse_pause=true query_response=true advertise_restart=true retired=true")
}
