package landirect

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
)

func TestLANPeerProofEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires private LAN")
	}
	makeEndpoint := func(seed byte) (*PeerEndpoint, *identity.Identity) {
		id, err := identity.FromSeed(bytes.Repeat([]byte{seed}, 32))
		if err != nil {
			t.Fatal(err)
		}
		ep, err := NewPeerEndpoint(id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ep.Close() })
		return ep, id
	}
	a, ka := makeEndpoint(1)
	b, kb := makeEndpoint(2)
	c, kc := makeEndpoint(3)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	accepted := make(chan *PeerConn, 4)
	serve := func(ep *PeerEndpoint, peer *identity.Identity, until time.Time) {
		ep.Serve(func() PeerAccess { return PeerAccess{PairUntil: until, Trusted: [][]byte{peer.Public()}} }, func(p *PeerConn) { accepted <- p })
	}
	until := time.Now().Add(time.Minute)
	serve(a, kb, until)
	serve(b, ka, until)
	serve(c, ka, time.Now().Add(-time.Minute))
	check := func(local, remote *PeerEndpoint, localID, remoteID *identity.Identity, access PeerAccess) {
		t.Helper()
		x, err := local.Dial(ctx, remote.Addrs(), access)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = x.Close() }()
		select {
		case y := <-accepted:
			if !bytes.Equal(x.Key, remoteID.Public()) || !bytes.Equal(y.Key, localID.Public()) || x.Transcript != y.Transcript || identity.Fingerprint(x.Key, localID.Public()) != identity.Fingerprint(y.Key, remoteID.Public()) {
				t.Fatal("peer mismatch")
			}
		case <-ctx.Done():
			t.Fatal("missing verified peer")
		}
	}
	check(a, b, ka, kb, PeerAccess{PairUntil: until})
	check(b, a, kb, ka, PeerAccess{PairUntil: until})
	check(a, c, ka, kc, PeerAccess{Trusted: [][]byte{kc.Public()}})
	invite := func(local *identity.Identity, id, purpose string) *PeerEndpoint {
		ep, err := NewInviteEndpoint(local, id, purpose)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ep.Close() })
		return ep
	}
	responder := invite(kb, "one", "add")
	serve(responder, ka, time.Time{})
	access := PeerAccess{Trusted: [][]byte{kb.Public()}}
	check(invite(ka, "one", "add"), responder, ka, kb, access)
	for _, wrong := range []*PeerEndpoint{a, invite(ka, "two", "add"), invite(ka, "one", "recover")} {
		if conn, err := wrong.Dial(ctx, responder.Addrs(), access); err == nil {
			_ = conn.Close()
			t.Fatal("invitation context mismatch")
		}
	}
	for _, v := range []struct {
		from, to *PeerEndpoint
		access   PeerAccess
	}{
		{a, a, PeerAccess{PairUntil: until}},
		{a, c, PeerAccess{PairUntil: until}},
		{a, b, PeerAccess{Trusted: [][]byte{kc.Public()}}},
		{c, b, PeerAccess{Trusted: [][]byte{kb.Public()}}},
		{a, b, PeerAccess{PairUntil: time.Now().Add(-time.Minute)}},
	} {
		if conn, err := v.from.Dial(ctx, v.to.Addrs(), v.access); err == nil {
			_ = conn.Close()
			t.Fatal("unexpected proof")
		}
	}
	if _, err := a.Dial(ctx, []string{"127.0.0.1:1"}, PeerAccess{PairUntil: until}); err == nil {
		t.Fatal("loopback admitted")
	}
	// Replay a real proof on a separate TLS connection. Invalid versions
	// and capability changes must fail even while pairing is open.
	x, err := a.Dial(ctx, b.Addrs(), PeerAccess{Trusted: [][]byte{kb.Public()}})
	if err != nil {
		t.Fatal(err)
	}
	<-accepted
	_ = x.Close()
	for _, hello := range []peerHello{{1, 1, 0}, {1, 2, 0}, {2, 1, 0}} {
		raw, _ := a.ep.dial(ctx, b.Addrs(), a.ep.socket.tlsConfig(peerProtocol, false, func([32]byte) bool { return true }))
		if raw == nil {
			t.Fatal("missing TLS stream")
		}
		_ = raw.SetDeadline(time.Now().Add(2 * DialTimeout))
		if _, err = raw.Write(hello[:]); err != nil {
			t.Fatal("hello write failed")
		}
		var reply peerHello
		_, err = io.ReadFull(raw, reply[:])
		if hello[0] == 1 && hello[1] == 1 {
			if err != nil {
				t.Fatal("valid hello rejected")
			}
			if _, err = raw.Write(ka.Prove(identity.RoleInitiator, x.Transcript)); err != nil {
				t.Fatal("proof write failed")
			}
			_, err = io.ReadFull(raw, reply[:1])
		}
		_ = raw.Close()
		if err == nil {
			t.Fatal("invalid hello or replay accepted")
		}
	}
	if len(accepted) != 0 || ctx.Err() != nil {
		t.Fatal("unexpected accept or timeout")
	}
}

// TestLANRecognitionReplayEndToEnd replays the same padded offer inside a
// second real TLS connection. Only the first exchange may obtain a reply.
func TestLANRecognitionReplayEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires private LAN")
	}
	newPeer := func(seed byte) *PeerEndpoint {
		id, err := identity.FromSeed(bytes.Repeat([]byte{seed}, 32))
		if err != nil {
			t.Fatal(err)
		}
		ep, err := NewPeerEndpoint(id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ep.Close() })
		return ep
	}
	a, b := newPeer(5), newPeer(6)
	grant := Relationship{Public: a.local.Public(), Secret: RecognitionSecret(bytes.Repeat([]byte{7}, 32))}
	access := PeerAccess{Recognize: []Relationship{grant}}
	b.Serve(func() PeerAccess { return access }, func(*PeerConn) { t.Error("offer alone authenticated") })
	offer := make([]byte, MaxRelationships*32)
	for pass := range 2 {
		conn, _ := a.ep.dial(t.Context(), b.Addrs(), a.ep.socket.tlsConfig(peerProtocol, false, func([32]byte) bool { return true }))
		if conn == nil {
			t.Fatal("missing TLS connection")
		}
		_ = conn.SetDeadline(time.Now().Add(2 * DialTimeout))
		i, r, err := exchangeHello(conn, a.local.Public(), access, false)
		if err != nil {
			t.Fatal(err)
		}
		if !isZeroKey(i[35:]) || !isZeroKey(r[35:]) {
			t.Fatal("stable identity in anonymous recognition")
		}
		if pass == 0 {
			state := conn.(*controlConn).ConnectionState()
			exporter, e := state.ExportKeyingMaterial("EXPORTER-unic-lan-identity-v1", nil, 32)
			if e != nil {
				t.Fatal(e)
			}
			copy(offer, grant.tag('I', i, r, exporter))
		}
		if _, err = conn.Write(offer); err != nil {
			t.Fatal("offer write")
		}
		var response [32]byte
		n, err := io.ReadFull(conn, response[:])
		_ = conn.Close()
		if pass == 0 && err != nil || pass == 1 && n != 0 {
			t.Fatal("unexpected recognition response")
		}
	}
}
