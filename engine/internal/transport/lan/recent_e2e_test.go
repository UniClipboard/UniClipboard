package lan

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/transport/lan/discovery"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// No discovery process, plugin or relay is started. Only the initial pairing
// sees the listener address. The re-dial must work after both sockets close.
func TestLANRecentEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires private LAN")
	}
	for _, mode := range []string{"forward", "reverse", "revoked", "network", "expired"} {
		if mode == "expired" && os.Getenv("UNIC_RECENT_TTL_E2E") != "1" {
			continue
		}
		t.Run(mode, func(t *testing.T) { recentScenario(t, mode) })
	}
}

func recentScenario(t *testing.T, mode string) {
	ctx, cancel := context.WithTimeout(t.Context(), 145*time.Second)
	defer cancel()
	a, b := startApprovalPeer(t, t.TempDir()), startApprovalPeer(t, t.TempDir())
	if mode == "reverse" {
		a, b = b, a
	}
	a.remote, b.remote = b.key.DeviceID(), a.key.DeviceID()
	addr := netip.MustParseAddrPort(b.endpoint.Addrs()[0])
	prefix := netip.PrefixFrom(addr.Addr(), addr.Addr().BitLen())
	network, retire := context.WithCancel(ctx)
	defer retire()
	link := discovery.New(network, prefix)
	type result struct {
		session *devices.LANSession
		err     error
	}
	incoming, outgoing := make(chan result, 2), make(chan result, 1)
	var paired atomic.Bool
	var accepts atomic.Int32
	initial := landirect.PeerAccess{PairUntil: time.Now().Add(time.Minute)}
	b.endpoint.Serve(func() landirect.PeerAccess {
		if paired.Load() {
			return b.service.RecognitionAccess()
		}
		return initial
	}, func(c *landirect.PeerConn) {
		accepts.Add(1)
		var r result
		if paired.Load() {
			r.session, r.err = b.service.LANReady(c, false)
		} else {
			r.session, r.err = b.service.NegotiateLAN(ctx, c, false)
		}
		incoming <- r
		<-ctx.Done()
	})
	get := func(ch chan result) *devices.LANSession {
		t.Helper()
		select {
		case r := <-ch:
			if r.err != nil {
				t.Fatal(r.err)
			}
			return r.session
		case <-ctx.Done():
			t.Fatal("readiness timeout")
			return nil
		}
	}
	feed := make(hintFeed, 1)
	source, withdraw := context.WithCancel(ctx)
	defer withdraw()
	done := make(chan error, 1)
	go func() { done <- link.Run(source, feed) }()
	publish := <-feed
	publish(discovery.Event{Handle: "bootstrap", Instance: "11111111111111111111111111111111", Address: addr, Expires: time.Now().Add(time.Minute)})
	first, err := link.Hints()[0].Dial(ctx, a.endpoint, initial)
	if err != nil {
		t.Fatal(err)
	}
	go func() { s, e := a.service.NegotiateLAN(ctx, first, true); outgoing <- result{s, e} }()
	a.approveLAN(ctx, t)
	b.approveLAN(ctx, t)
	x, y := get(outgoing), get(incoming)
	paired.Store(true)
	withdraw()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal("bootstrap source did not cancel")
	}
	if len(link.Hints()) != 0 {
		t.Fatal("bootstrap remained")
	}
	if _, ok := link.Recent(a.remote); ok {
		t.Fatal("unadmitted connection was remembered")
	}
	start := func(s *devices.LANSession, p *approvalPeer) *duplex {
		t.Helper()
		d, e := startApproved(ctx, s, p)
		if e != nil {
			t.Fatal(e)
		}
		return d
	}
	out, in := start(x, a), start(y, b)
	out.stopApproved()
	in.stopApproved()
	if !out.mux.IsClosed() || !in.mux.IsClosed() {
		t.Fatal("old stream survived")
	}
	if _, ok := link.Recent(b.remote); ok {
		t.Fatal("inbound source port cached")
	}
	if len(link.Hints()) != 0 {
		t.Fatal("recent endpoint listed for pairing")
	}
	denied := func(l *discovery.Link) {
		t.Helper()
		if _, e := a.service.ReconnectRecent(ctx, l, a.endpoint, a.remote); e == nil {
			t.Fatal("unexpected reconnect")
		}
	}
	denied(discovery.New(ctx, prefix))
	if mode == "revoked" || mode == "network" {
		if mode == "revoked" {
			bind, err := a.db.InstanceBinding(a.remote, store.LANInstance)
			if err != nil || a.db.RemoveBinding(bind.ID, bind.Revision) != nil {
				t.Fatal("cannot revoke grant")
			}
		} else {
			retire()
		}
		denied(link)
		if _, ok := link.Recent(a.remote); ok || accepts.Load() != 1 {
			t.Fatal("inactive hint survived")
		}
		t.Logf("denied=%s", mode)
		return
	}
	if mode == "expired" {
		time.Sleep(121 * time.Second)
		denied(link)
		if accepts.Load() != 1 {
			t.Fatal("expired address dialed")
		}
		t.Log("denied=expired ttl_s=120")
		return
	}
	then := time.Now()
	next, e := a.service.ReconnectRecent(ctx, link, a.endpoint, a.remote)
	if e != nil {
		t.Fatal(e)
	}
	ready := time.Since(then)
	remote := get(incoming)
	fresh, _ := next.Socket()
	if accepts.Load() != 2 || first.Transcript == fresh.Transcript || fresh.FirstContact {
		t.Fatal("missing fresh paired handshake")
	}
	out, in = start(next, a), start(remote, b)
	defer out.stopApproved()
	defer in.stopApproved()
	for i, d := range []*duplex{out, in} {
		id := mode + string(rune('a'+i))
		src := &fixtureSource{data: bytes.Repeat([]byte(fixtureID(id)), 16)}
		res, err := src.send(ctx, d, id)
		if err != nil || res.ReceiptStage != rpc.ReceiptRemoteReceived {
			t.Fatal("no receipt")
		}
		dst := []*approvalPeer{b, a}[i]
		row, err := dst.db.GetHistory(fixtureID("receive-"+id), 0, true)
		if err != nil || len(row.Parts) != 1 || !bytes.Equal(row.Parts[0].Inline, src.data) || dst.commits.Load() != 1 {
			t.Fatal("history mismatch")
		}
	}
	t.Logf("recent_only=true mdns=off tailcat=absent old_closed=true fresh_proof=true ready_us=%d directions=2 commits=2 receipts=2", ready.Microseconds())
	if mode == "forward" {
		bind, e := a.db.InstanceBinding(a.remote, store.LANInstance)
		if e != nil {
			t.Fatal(e)
		}
		paused, e := a.db.SetBindingSync(bind.ID, bind.Revision, false)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = a.db.SetBindingSync(paused.ID, paused.Revision, true); e != nil {
			t.Fatal(e)
		}
		denied(link)
		t.Log("denied=changed_revision")
	} else {
		if err := b.endpoint.Close(); err != nil {
			t.Fatal(err)
		}
		denied(link)
		t.Log("denied=listener_closed")
	}
	if _, ok := link.Recent(a.remote); ok || accepts.Load() != 2 {
		t.Fatal("failed hint still active")
	}
}
