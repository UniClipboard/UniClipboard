package lan

import (
	"bytes"
	"context"
	"errors"
	"net"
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
	for _, mode := range []string{"both", "race", "same", "drain", "interrupt", "lost", "unknown", "tamper", "revoked", "network", "permission", "long"} {
		if mode == "long" && os.Getenv("UNIC_RECENT_LONG_E2E") != "1" {
			continue
		}
		t.Run(mode, func(t *testing.T) { recentScenario(t, mode) })
	}
}

func recentScenario(t *testing.T, mode string) {
	ctx, cancel := context.WithTimeout(t.Context(), 145*time.Second)
	defer cancel()
	a, b := startApprovalPeer(t, t.TempDir()), startApprovalPeer(t, t.TempDir())
	a.remote, b.remote = b.key.DeviceID(), a.key.DeviceID()
	addr := netip.MustParseAddrPort(b.endpoint.Addrs()[0])
	prefix := netip.PrefixFrom(addr.Addr(), addr.Addr().BitLen())
	network, retire := context.WithCancel(ctx)
	defer retire()
	if mode == "permission" {
		for _, p := range []*approvalPeer{a, b} {
			_ = p.endpoint.Close()
			scoped, err := landirect.NewPeerEndpointOn(network, p.key, addr.Addr())
			if err != nil || len(scoped.Addrs()) != 1 {
				t.Fatal("scoped listener missing")
			}
			p.endpoint = scoped
		}
		addr = netip.MustParseAddrPort(b.endpoint.Addrs()[0])
	}
	link := discovery.New(network, prefix)
	other := discovery.New(network, prefix)
	type result struct {
		session *devices.LANSession
		err     error
	}
	incoming, outgoing := make(chan result, 2), make(chan result, 1)
	var paired atomic.Bool
	var accepts atomic.Int32
	initial := landirect.PeerAccess{PairUntil: time.Now().Add(time.Minute)}
	serve := func(p *approvalPeer, l *discovery.Link) {
		p.endpoint.Serve(func() landirect.PeerAccess {
			if paired.Load() {
				return p.service.RecognitionAccess()
			}
			return initial
		}, func(c *landirect.PeerConn) {
			accepts.Add(1)
			var r result
			if !l.Attach(c) {
				incoming <- result{err: landirect.ErrUnreachable}
				return
			}
			if paired.Load() {
				if mode == "tamper" {
					c.Conn = corruptPort{c.Conn}
				}
				r.session, r.err = p.service.LANReady(c, false)
			} else {
				r.session, r.err = p.service.NegotiateLAN(ctx, c, false)
			}
			incoming <- r
			<-ctx.Done()
		})
	}
	serve(b, other)
	serve(a, link)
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
	if mode == "permission" {
		// Browser cancellation above must leave permitted unicast usable.
		good := &fixtureSource{data: []byte("before")}
		if r, e := good.send(ctx, out, "before"); e != nil || r.ReceiptStage != rpc.ReceiptRemoteReceived || b.commits.Load() != 1 {
			t.Fatal("multicast cancellation stopped transfer")
		}
		retire()
		for _, d := range []*duplex{out, in} {
			select {
			case <-d.mux.CloseChan():
			case <-time.After(time.Second):
				t.Fatal("permission loss left session open")
			}
		}
		denied := &fixtureSource{data: []byte("after")}
		if _, e := denied.send(ctx, out, "after"); e == nil || denied.reads.Load() != 0 || b.commits.Load() != 1 {
			t.Fatal("revoked transfer consumed body")
		}
		if _, ok := link.Recent(a.remote); ok || len(a.service.RecognitionAccess().Recognize) != 1 {
			t.Fatal("wrong grant lifetime")
		}
		deadline := time.Now().Add(time.Second)
		for {
			c, e := net.DialTimeout("tcp", addr.String(), time.Second)
			if e != nil {
				break
			}
			_ = c.Close()
			if time.Now().After(deadline) {
				t.Fatal("permission revoked but listener still accepts")
			}
			time.Sleep(time.Millisecond)
		}
		if c, e := landirect.NewPeerEndpointOn(network, a.key, addr.Addr()); e == nil {
			_ = c.Close()
			t.Fatal("reopened revoked generation")
		}
		restored, e := landirect.NewPeerEndpointOn(ctx, a.key, addr.Addr())
		if e != nil {
			t.Fatal("failed to restore permitted endpoint")
		}
		defer func() { _ = restored.Close() }()
		if restored.Fingerprint() == a.endpoint.Fingerprint() {
			t.Fatal("reused authorization epoch listener")
		}
		t.Log("multicast_off=delivered revoked_reads=0 approved_peers=1 listener_closed=true")
	}
	out.stopApproved()
	in.stopApproved()
	if mode == "permission" {
		return
	}
	if !out.mux.IsClosed() || !in.mux.IsClosed() {
		t.Fatal("old stream survived")
	}
	if _, ok := other.Recent(b.remote); !ok {
		t.Fatal("acceptor did not learn listener")
	}
	if len(link.Hints())+len(other.Hints()) != 0 {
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
	if mode == "tamper" {
		denied(link)
		if _, ok := link.Recent(a.remote); ok || accepts.Load() != 2 {
			t.Fatal("tampered listener retained")
		}
		t.Log("denied=tampered_port")
		return
	}
	if mode == "long" {
		time.Sleep(121 * time.Second)
		_, okA := link.Recent(a.remote)
		_, okB := other.Recent(b.remote)
		if !okA || !okB || accepts.Load() != 1 {
			t.Fatal("listeners lost or unsolicited dial")
		}
		t.Log("idle_s=121 both_listeners=true accepts=1")
	}
	if mode == "lost" || mode == "unknown" || mode == "race" || mode == "same" || mode == "drain" || mode == "interrupt" {
		raceSessions(ctx, t, a, b, link, other, func() *devices.LANSession { return get(incoming) }, mode)
		return
	}
	previous := first.Transcript
	// The original acceptor must reconnect first without any introduction.
	for i, dialer := range []*approvalPeer{b, a} {
		receiver := []*approvalPeer{a, b}[i]
		l := []*discovery.Link{other, link}[i]
		then := time.Now()
		next, e := dialer.service.ReconnectRecent(ctx, l, dialer.endpoint, dialer.remote)
		if e != nil {
			t.Fatal("independent reconnect failed")
		}
		ready := time.Since(then)
		remote := get(incoming)
		fresh, _ := next.Socket()
		if accepts.Load() != int32(i+2) || previous == fresh.Transcript || first.Transcript == fresh.Transcript || fresh.FirstContact {
			t.Fatal("missing fresh paired handshake")
		}
		previous = fresh.Transcript
		out, in = start(next, dialer), start(remote, receiver)
		for j, d := range []*duplex{out, in} {
			id := mode + string(rune('a'+2*i+j))
			src := &fixtureSource{data: bytes.Repeat([]byte(fixtureID(id)), 16)}
			res, err := src.send(ctx, d, id)
			if err != nil || res.ReceiptStage != rpc.ReceiptRemoteReceived {
				t.Fatal("no receipt")
			}
			dst := []*approvalPeer{receiver, dialer}[j]
			row, err := dst.db.GetHistory(fixtureID("receive-"+id), 0, true)
			if err != nil || len(row.Parts) != 1 || !bytes.Equal(row.Parts[0].Inline, src.data) || dst.commits.Load() != int32(i+1) {
				t.Fatal("history mismatch")
			}
		}
		out.stopApproved()
		in.stopApproved()
		if !out.mux.IsClosed() || !in.mux.IsClosed() {
			t.Fatal("reconnected socket survived")
		}
		t.Logf("recent_only=true dialer=%s mdns=off tailcat=absent old_closed=true fresh_proof=true ready_us=%d directions=2 commits=2 receipts=2", []string{"B", "A"}[i], ready.Microseconds())
	}
	if mode == "both" {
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
		if _, ok := link.Recent(a.remote); !ok || accepts.Load() != 3 {
			t.Fatal("transient failure removed listener")
		}
		t.Log("denied=listener_closed retained=true")
		return
	}
	if _, ok := link.Recent(a.remote); ok || accepts.Load() != 3 {
		t.Fatal("failed hint still active")
	}
}

// Change the listener field after authentication, before TLS encryption.
type corruptPort struct{ net.Conn }

func (c corruptPort) Write(p []byte) (int, error) {
	if len(p) == 34 {
		p = append([]byte(nil), p...)
		p[1] ^= 1
	}
	return c.Conn.Write(p)
}

// Exercise real paired TLS connections with opposite registration order. Both
// hosts must choose the same socket even if each sees its own dial last.
func raceSessions(ctx context.Context, t *testing.T, a, b *approvalPeer, left, right *discovery.Link, accept func() *devices.LANSession, mode string) {
	t.Helper()
	type pair struct{ local, remote *devices.LANSession }
	var sockets [2]pair
	dial := func(i int, p *approvalPeer, l *discovery.Link, reverse bool, done chan<- int) {
		// One discovery link intentionally coalesces same-endpoint dials.
		// For the second same-direction connection exercise a separate source
		// directly against the real listener, still requiring paired recognition.
		var x *devices.LANSession
		var e error
		if mode == "same" && i == 1 {
			var c *landirect.PeerConn
			// The receiving fixture attaches only its first interface.
			hints := b.endpoint.Addrs()
			if len(hints) > 1 {
				t.Log("listener_scope=multiple accepted_interfaces=1")
			}
			c, e = p.endpoint.Dial(ctx, hints[:1], p.service.RecognitionAccess())
			if e != nil {
				t.Log("independent dial failed before readiness")
			}
			if e == nil {
				x, e = p.service.LANReady(c, true)
			}
		} else {
			x, e = p.service.ReconnectRecent(ctx, l, p.endpoint, p.remote)
		}
		if e != nil {
			done <- -1 - i
			return
		}
		if reverse {
			sockets[i].remote = x
		} else {
			sockets[i].local = x
		}
		done <- i
	}
	done := make(chan int, 2)
	go dial(0, a, left, false, done)
	if mode == "same" {
		go dial(1, a, left, false, done)
	} else {
		go dial(1, b, right, true, done)
	}
	firstDial, secondDial := <-done, <-done
	if firstDial < 0 || secondDial < 0 {
		t.Fatalf("paired dial failed source=%d", -1-min(firstDial, secondDial))
	}
	for range 2 {
		in := accept()
		raw, _ := in.Socket()
		for i, p := range sockets {
			x := p.local
			if x == nil {
				x = p.remote
			}
			sock, _ := x.Socket()
			if sock.Transcript != raw.Transcript {
				continue
			}
			if p.local == nil {
				sockets[i].local = in
			} else {
				sockets[i].remote = in
			}
		}
	}
	var one, two Sessions
	start := func(pool *Sessions, host *approvalPeer, s *devices.LANSession) {
		t.Helper()
		if s == nil {
			t.Fatal("unmatched transcript")
		}
		link, err := pool.Start(ctx, s, host, host.key.DeviceID())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(link.Stop)
	}
	if mode == "lost" || mode == "unknown" {
		id, view := fixtureID("receipt")[:32], fixtureID("content")
		src := &fixtureSource{data: []byte("content")}
		committed := make(chan struct{})
		var queries atomic.Int32
		b.lookup = func(peer, transfer, hash string) bool {
			queries.Add(1)
			return mode == "lost" && peer == b.remote && transfer == id && hash == view && b.commits.Load() == 1
		}
		b.afterCommit = func() {
			two.current(b.remote).Cancel()
			close(committed)
		}
		start(&one, a, sockets[0].local)
		start(&two, b, sockets[0].remote)
		old := one.current(a.remote)
		result := make(chan bool, 1)
		go func() {
			msg := rpc.Send{DispatchID: id, Clip: rpc.Clip{WireID: id, Origin: "fixture", Hash: view, Parts: []rpc.ClipPart{{Kind: "representation", MIME: "text/plain", Size: 7}}}}
			res, e := old.SendClip(ctx, msg, src, func() bool { return true }, nil)
			result <- e == nil && res.ReceiptStage == rpc.ReceiptRemoteReceived
		}()
		select {
		case <-committed:
		case <-time.After(3 * time.Second):
			t.Fatal("commit missing")
		}
		<-old.Done()
		start(&two, b, sockets[1].remote)
		start(&one, a, sockets[1].local)
		ok := <-result
		if ok != (mode == "lost") || queries.Load() != 1 || b.commits.Load() != 1 || src.reads.Load() != 7 {
			t.Fatalf("confirmed=%t queries=%d commits=%d bytes=%d", ok, queries.Load(), b.commits.Load(), src.reads.Load())
		}
		t.Logf("confirmed=%t queries=1 commits=1 bodies=1", ok)
		return
	}
	if mode == "drain" || mode == "interrupt" {
		// Admit work on the direction that loses the tie, then hold its commit.
		if a.key.DeviceID() < b.key.DeviceID() {
			sockets[0], sockets[1] = sockets[1], sockets[0]
		}
		start(&one, a, sockets[0].local)
		start(&two, b, sockets[0].remote)
		old := one.current(a.remote)
		admitted, resume, receipt := make(chan struct{}), make(chan struct{}), make(chan bool, 1)
		b.beforeCommit = func() bool {
			close(admitted)
			select {
			case <-resume:
				return sockets[0].remote.Current()
			case <-ctx.Done():
				return false
			}
		}
		go func() {
			src := &fixtureSource{data: bytes.Repeat([]byte{7}, 512)}
			res, e := src.send(ctx, old.duplex, "draining")
			receipt <- e == nil && res.ReceiptStage == rpc.ReceiptRemoteReceived
		}()
		select {
		case <-admitted:
		case <-time.After(3 * time.Second):
			t.Fatal("no admission")
		}
		start(&one, a, sockets[1].local)
		start(&two, b, sockets[1].remote)
		if mode == "interrupt" {
			queued := two.current(b.remote)
			bind, err := b.db.InstanceBinding(b.remote, store.LANInstance)
			if err != nil || b.db.RemoveBinding(bind.ID, bind.Revision) != nil {
				t.Fatal("cannot revoke during drain")
			}
			two.Stop(b.remote)
			close(resume)
			src := &fixtureSource{data: []byte("late")}
			_, sendErr := src.send(ctx, queued.duplex, "queued")
			if <-receipt || sendErr == nil || src.reads.Load() != 0 || two.Connected(b.remote) {
				t.Fatal("revoked stream was admitted")
			}
			t.Log("drain_revoked=true queued_reads=0 receipt=false")
			return
		}
		close(resume)
		if !<-receipt || b.commits.Load() != 1 || old == one.current(a.remote) {
			t.Fatal("lost admitted transfer")
		}
		select {
		case <-old.Done():
		case <-time.After(time.Second):
			t.Fatal("retired socket retained")
		}
		t.Log("admitted=1 commits=1 receipts=1 retired=1")
		return
	}
	start(&one, a, sockets[0].local)
	start(&two, b, sockets[1].remote)
	start(&one, a, sockets[1].local)
	start(&two, b, sockets[0].remote)
	x, y := one.current(a.remote), two.current(b.remote)
	if x == nil || y == nil || x.transcript != y.transcript || !x.Authorized() || !y.Authorized() {
		t.Fatal("different primary sessions")
	}
	receipts := make(chan bool, 2)
	for i, link := range []*Approved{x, y} {
		go func() {
			src := &fixtureSource{data: bytes.Repeat([]byte{4}, 512)}
			res, e := src.send(ctx, link.duplex, []string{"forward", "reverse"}[i])
			receipts <- e == nil && res.ReceiptStage == rpc.ReceiptRemoteReceived
		}()
	}
	first, second := <-receipts, <-receipts
	if !first || !second || a.commits.Load() != 1 || b.commits.Load() != 1 {
		t.Fatal("missing or duplicate commit")
	}
	t.Log("simultaneous_dials=2 primary=1 commits=2 receipts=2")
}
