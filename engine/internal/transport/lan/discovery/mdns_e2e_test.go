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
	go func() { done <- source.Run(ctx, func(Event) {}) }()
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
