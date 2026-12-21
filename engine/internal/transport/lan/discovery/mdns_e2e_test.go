package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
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
	v6 := os.Getenv("UNIC_MDNS_IPV6") == "1"
	network := "udp4"
	group := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
	endpoint := netip.MustParseAddrPort("192.0.2.1:42318")
	if v6 {
		network = "udp6"
		group.IP = net.ParseIP("ff02::fb")
		endpoint = netip.MustParseAddrPort("[fd00:3318::42]:42318")
	}
	socket, err := net.ListenMulticastUDP(network, loop, group)
	if err != nil {
		t.Fatal("multicast listener unavailable")
	}
	defer func() { _ = socket.Close() }()
	if v6 {
		group.Zone = loop.Name
	}
	pc, err := multicast(socket, loop, v6)
	if err != nil {
		t.Fatal("observer metadata unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	source := &MDNS{Interface: loop, Endpoint: endpoint, Authorized: true, PairUntil: time.Now().Add(2 * time.Second)}
	done := make(chan error, 1)
	go func() {
		done <- New(ctx, netip.PrefixFrom(endpoint.Addr(), endpoint.Addr().BitLen())).Advertise(ctx, source)
	}()
	if socket.SetReadDeadline(time.Now().Add(5*time.Second)) != nil {
		t.Fatal("cannot bound observation")
	}
	var raw [1500]byte
	var previous, host string
	var messages, size, refreshes int
	start := time.Now()
	for messages < 4 {
		n, index, _, err := pc.read(raw[:])
		if err != nil {
			t.Fatalf("incomplete multicast lifecycle after %d records", messages)
		}
		if index != loop.Index {
			continue
		}
		var msg dnsmessage.Message
		if msg.Unpack(raw[:n]) != nil || !msg.Response || len(msg.Answers) != 1 || msg.Answers[0].Header.Name.String() != service {
			continue
		}
		// Other isolated tests can share the loopback multicast group.
		if len(msg.Additionals) == 3 {
			_, v := component(&msg.Additionals[2])
			if v.ip != endpoint.Addr() {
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
			if messages == 0 {
				query := dnsmessage.Message{Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(service), Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET}}}
				buf, err := query.Pack()
				if err != nil {
					t.Fatal("invalid query")
				}
				if _, err = socket.WriteToUDP(buf, group); err != nil {
					t.Fatal("refresh query unavailable")
				}
			}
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
	if source.Instance() != "" || refreshes == 0 {
		t.Fatal("missing refresh or retained instance")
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
	var local bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&local, nil))
	m := &MDNS{Endpoint: endpoint, logger: logger}
	if link.Advertise(ctx, m) != nil || link.Run(ctx, m) != nil || m.Instance() != "" {
		t.Fatal("ineligible discovery")
	}
	// Lose the selected link before socket creation. Neither a disabled
	// attempt nor normal cancellation may emit a warning. A failed start
	// must release advertising ownership so the same source can recover.
	m.Authorized = true
	if link.Advertise(ctx, m) == nil || m.Instance() != "" || len(link.Hints()) != 0 {
		t.Fatal("missing interface left a live advertisement")
	}
	var warning map[string]any
	if json.Unmarshal(local.Bytes(), &warning) != nil || len(warning) != 6 ||
		warning["msg"] != "sync.lan_discovery" || warning["level"] != "WARN" ||
		warning["stage"] != "link" || warning["family"] != "ipv4" || warning["reason"] != "unavailable" {
		t.Fatal("missing or unsafe local discovery diagnostic")
	}
	local.Reset()
	m.Authorized = false
	m.Interface = &ifaces[i]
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
	if local.Len() != 0 {
		t.Fatal("unexpected discovery warning during recovery or retirement")
	}
	t.Log("missing_link_warning=1 recovered=true pair_expired=true browse_pause=true query_response=true advertise_restart=true retired=true")
}

func TestLANMDNSFamiliesEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_MDNS_E2E") != "1" {
		t.Skip("requires multicast loopback")
	}
	interfaces, _ := net.Interfaces()
	i := slices.IndexFunc(interfaces, func(n net.Interface) bool { return n.Flags&net.FlagLoopback != 0 })
	if i < 0 {
		t.Fatal("loopback unavailable")
	}
	loop := &interfaces[i]
	t.Run("ipv6", func(t *testing.T) {
		ctx, stop := context.WithTimeout(t.Context(), 4*time.Second)
		defer stop()
		addr := netip.MustParseAddrPort("[fd00:3318::3]:43188")
		prefix := netip.PrefixFrom(addr.Addr(), 64)
		link := New(ctx, prefix)
		done := make(chan error, 2)
		m := &MDNS{Interface: loop, Endpoint: addr, Authorized: true}
		go func() {
			done <- link.Run(ctx, &MDNS{Interface: loop, Authorized: true, Endpoint: netip.MustParseAddrPort("[fd00:3318::4]:43188")})
		}()
		go func() { done <- link.Advertise(ctx, m) }()
		for len(link.Hints()) == 0 {
			select {
			case <-link.Changed():
			case err := <-done:
				t.Fatalf("IPv6 operation exited (%T)", err)
			case <-ctx.Done():
				t.Fatal("no IPv6 response")
			}
		}
		h := link.Hints()[0]
		if h.Address != addr || h.Handle != m.Instance() || h.Instance != "" {
			t.Fatal("incorrect AAAA response")
		}
		stop()
		for range 2 {
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatal("IPv6 cleanup")
			}
		}
		if len(link.Hints()) != 0 {
			t.Fatal("retired IPv6 observation")
		}
		t.Log("ipv6=true records=PTR,SRV,TXT,AAAA retired=1")
	})
	t.Run("split", func(t *testing.T) {
		ctx, stop := context.WithTimeout(t.Context(), 6*time.Second)
		defer stop()
		addr := netip.MustParseAddrPort("192.168.23.54:42319")
		link := New(ctx, netip.PrefixFrom(addr.Addr(), 32))
		done := make(chan error, 1)
		go func() { done <- link.Run(ctx, &MDNS{Interface: loop, Authorized: true}) }()
		dst := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
		socket, err := net.ListenMulticastUDP("udp4", loop, dst)
		if err != nil {
			t.Fatal("sender unavailable")
		}
		defer func() { _ = socket.Close() }()
		pc := ipv4.NewPacketConn(socket)
		if pc.SetMulticastInterface(loop) != nil || pc.SetMulticastLoopback(true) != nil || pc.SetMulticastTTL(0) != nil {
			t.Fatal("sender isolation")
		}
		a := announcement{randomName(), randomName(), addr, true}
		raw, e := a.packet(12)
		var m dnsmessage.Message
		if e != nil || m.Unpack(raw) != nil {
			t.Fatal("malformed fixture")
		}
		send := func(r dnsmessage.Resource, ttl uint32) {
			r.Header.TTL = ttl
			packet := dnsmessage.Message{Response: true, Authoritative: true, Answers: []dnsmessage.Resource{r}}
			b, err := packet.Pack()
			if err != nil {
				t.Fatal(err)
			}
			if _, err = socket.WriteToUDP(b, dst); err != nil {
				t.Fatal("fixture send")
			}
		}
		time.Sleep(100 * time.Millisecond)
		send(m.Additionals[2], 1)
		time.Sleep(1150 * time.Millisecond)
		send(m.Additionals[1], 15)
		send(m.Answers[0], 10)
		send(m.Additionals[0], 12)
		time.Sleep(100 * time.Millisecond)
		if len(link.Hints()) != 0 {
			t.Fatal("combined expired records")
		}
		send(m.Additionals[2], 8)
		await := func(n int) {
			t.Helper()
			for len(link.Hints()) != n {
				select {
				case <-link.Changed():
				case <-time.After(time.Second):
					t.Fatal("split bundle did not converge")
				}
			}
		}
		await(1)
		h := link.Hints()[0]
		if h.Address != addr || h.Instance != a.instance || time.Until(h.Expires) > 8*time.Second {
			t.Fatal("bundle mismatch")
		}
		send(m.Answers[0], 0)
		await(0)
		stop()
		if !errors.Is(<-done, context.Canceled) {
			t.Fatal("browser exit")
		}
		t.Log("split=4 expired_record=ignored goodbye=withdrawn")
	})
}

// Accept only a complete self-contained service bundle. Do not use system DNS
// to fill gaps or combine address records from unrelated responses.
func readBundle(msg *dnsmessage.Message, own string) (Event, bool) {
	if !msg.Response || msg.RCode != 0 || msg.Truncated || len(msg.Answers) != 1 {
		return Event{}, false
	}
	ptr := msg.Answers[0]
	body, ok := ptr.Body.(*dnsmessage.PTRResource)
	if !ok || ptr.Header.Name.String() != service {
		return Event{}, false
	}
	id := opaque(body.PTR, service)
	if id == "" || id == own {
		return Event{}, false
	}
	e := Event{Handle: id}
	if ptr.Header.TTL == 0 {
		e.Withdraw = true
		return e, true
	}
	if len(msg.Additionals) != 3 {
		return Event{}, false
	}
	var host dnsmessage.Name
	var port uint16
	var ip netip.Addr
	var addressName dnsmessage.Name
	var version bool
	ttl := ptr.Header.TTL
	for _, r := range msg.Additionals {
		ttl = min(ttl, r.Header.TTL)
		switch v := r.Body.(type) {
		case *dnsmessage.SRVResource:
			if r.Header.Name != body.PTR || opaque(v.Target, "local.") == "" {
				return Event{}, false
			}
			host, port = v.Target, v.Port
		case *dnsmessage.TXTResource:
			version = r.Header.Name == body.PTR && slices.Contains(v.TXT, "v=1")
			if slices.Contains(v.TXT, "p=1") {
				e.Instance = id
			}
		case *dnsmessage.AResource:
			addressName, ip = r.Header.Name, netip.AddrFrom4(v.A)
		case *dnsmessage.AAAAResource:
			addressName, ip = r.Header.Name, netip.AddrFrom16(v.AAAA)
		}
	}
	e.Address = netip.AddrPortFrom(ip, port)
	e.Expires = time.Now().Add(time.Duration(ttl) * time.Second)
	return e, version && port != 0 && host == addressName && ip.IsValid()
}
