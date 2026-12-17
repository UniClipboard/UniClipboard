//go:build unic_e2e

package engine_test

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/transport/lan/discovery"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/wire"
)

func approveDiscovery(t *testing.T, host *engine.Engine, id string) {
	t.Helper()
	waitUntil(t, 5*time.Second, "scoped LAN consent", func() bool {
		peers, err := host.ListDevices(t.Context())
		if err != nil {
			return false
		}
		for _, d := range peers {
			if d.ID != id || d.LANRequestID == "" {
				continue
			}
			for _, b := range d.Bindings {
				if b.InstanceID != api.LANInstance {
					continue
				}
				req := api.LANDecision{Action: "allow", RequestID: d.LANRequestID, Approval: api.ApproveDeviceRequest{ID: id, ExpectedRevision: d.Revision, Bindings: []api.BindingRequest{{ID: b.ID, ExpectedRevision: b.Revision}}}}
				if err := host.DecideLAN(t.Context(), req); err != nil {
					t.Fatal(err)
				}
				return true
			}
		}
		return false
	})
}

func TestLANSessionDiscoveryEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("needs private LAN")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	trA, trB := newToggleTransport(), newToggleTransport()
	pa, pb := tailcat.NewOn(trA), tailcat.NewOn(trB)
	start := func(name string, p *tailcat.Plugin) *engine.Engine {
		e := startRelayTestEngineWithPlugin(t, name, "", false, 0, p, engine.Options{})
		if err := updateRelayEngineSettings(t, e, func(s *engine.Settings) { s.Sync.LanDirect.Enabled = true }); err != nil {
			t.Fatal(err)
		}
		return e
	}
	a, b := start("a", pa), start("b", pb)
	aid, bid := pairAndConnect(t, a, b)
	waitUntil(t, 8*time.Second, "negotiated endpoint support", func() bool { return a.LANDirectCandidatesForE2E() == 1 && b.LANDirectCandidatesForE2E() == 1 })
	left, la, err := a.LANInviteForE2E(bid)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = left.Close() }()
	right, ra, err := b.LANInviteForE2E(aid)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = right.Close() }()
	local := netip.MustParseAddrPort(left.Addrs()[0]).Addr()
	network, revoke := context.WithCancel(ctx)
	defer revoke()
	link := discovery.New(network, netip.PrefixFrom(local, local.BitLen()))
	frames := make(chan wire.LANEndpoint, 1)
	source, withdraw := context.WithCancel(ctx)
	defer withdraw()
	done := make(chan error, 1)
	go func() { done <- link.Run(source, discovery.Tailcat{Peer: bid, Frames: frames}) }()
	// Only this isolated fixture replaces the old listener advertisement.
	// Backend admission still checks negotiated capability and trust revision.
	pa.SetLANEndpointHandler(func(peer, session string, _ uint64, frame wire.LANEndpoint) {
		current, ok := pa.LANDirectSession(peer)
		if ok && peer == bid && session == current && frame.CertFP == right.Fingerprint() {
			select {
			case frames <- frame:
			case <-ctx.Done():
			}
		}
	}, nil)
	session, ok := pb.LANDirectSession(aid)
	if !ok {
		t.Fatal("session absent")
	}
	frame := wire.LANEndpoint{Addrs: right.Addrs(), CertFP: right.Fingerprint(), ExpiresAtMS: time.Now().Add(time.Minute).UnixMilli()}
	if err := pb.SendLANEndpoint(ctx, aid, session, frame); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, "authorized source", func() bool { return len(link.Hints()) == 1 })
	results := make(chan error, 2)
	inbound := make(chan *landirect.PeerConn, 1)
	right.Serve(func() landirect.PeerAccess { return ra }, func(c *landirect.PeerConn) {
		inbound <- c
		results <- b.AcceptLANForE2E(ctx, c, false)
		<-ctx.Done()
	})
	x, err := link.Hints()[0].Dial(ctx, left, la)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = x.Close() }()
	go func() { results <- a.AcceptLANForE2E(ctx, x, true) }()
	approveDiscovery(t, a, bid)
	approveDiscovery(t, b, aid)
	for range 2 {
		select {
		case e := <-results:
			if e != nil {
				t.Fatal(e)
			}
		case <-ctx.Done():
			t.Fatal("readiness timeout")
		}
	}
	y := <-inbound
	trA.SetBlocked(true)
	trB.SetBlocked(true)
	waitUntil(t, 3*time.Second, "disconnect", func() bool { _, ok := pa.LANDirectSession(bid); return !ok })
	withdraw()
	<-done
	if len(link.Hints()) != 0 {
		t.Fatal("disabled source retained addresses")
	}
	for _, pair := range [][2]*landirect.PeerConn{{x, y}, {y, x}} {
		_ = pair[0].SetDeadline(time.Now().Add(time.Second))
		_ = pair[1].SetDeadline(time.Now().Add(time.Second))
		var got [1]byte
		if _, err := pair[0].Write([]byte{1}); err != nil {
			t.Fatal("write after disconnect")
		}
		if _, err := io.ReadFull(pair[1], got[:]); err != nil || got[0] != 1 {
			t.Fatal("read after disconnect")
		}
	}
	revoke()
	_ = y.SetReadDeadline(time.Now().Add(time.Second))
	var sentinel [1]byte
	if _, err := y.Read(sentinel[:]); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("permission revocation left LAN open")
	}
	t.Log("network_revoked=true session_closed=true")
	t.Log("tailcat_session=disconnected multicast=off source_hints=0 bidirectional_socket_probes=2")
}
