package lan

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Only the fixture provisions pins. Calls to introduction or file services
// must fail the test even if the ordinary backend would have been available.
type fixturePeer struct {
	beforeCommit func() bool
	afterCommit  func()
	lookup       func(string, string, string) bool

	revokeAfterRoute atomic.Bool
	trustChecks      atomic.Int32
	db               *store.Store
	remote           string
	reject           atomic.Bool
	commits          atomic.Int32
	paused, resume   chan struct{}
}

func fixtureID(label string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(label)))
}

func (p *fixturePeer) Trusted(peer string) (Binding, bool) {
	if p.revokeAfterRoute.Load() && p.trustChecks.Add(1) > 1 {
		return Binding{}, false
	}
	return Binding{ID: peer, Revision: 1}, peer == p.remote
}

func (p *fixturePeer) OpenClip(_ context.Context, c *Conn, m rpc.Clip) (rpc.ReceiveGrant, error) {
	if !c.Authorized() || c.Peer() != p.remote || p.reject.Load() {
		return rpc.ReceiveGrant{Decision: rpc.DecisionDiscard}, nil
	}
	grantID := fixtureID("receive-" + m.WireID)
	return rpc.ReceiveGrant{Decision: rpc.DecisionAccept, ReceiveID: &grantID}, nil
}

func (p *fixturePeer) Receive(ctx context.Context, id string, parts plugin.ReceiveParts) (string, error) {
	_, r, err := parts.Next(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = r.Close() }()
	if id == fixtureID("receive-large") {
		// Stop consuming after one MiB. Flow control must stall this stream
		// without starving either direction on the same TLS socket.
		if _, err := io.CopyN(io.Discard, r, 1<<20); err != nil {
			return "", err
		}
		close(p.paused)
		select {
		case <-p.resume:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		if _, err := io.Copy(io.Discard, r); err != nil {
			return "", err
		}
		return "", errors.New("large body was not cancelled")
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	if _, _, err = parts.Next(ctx); !errors.Is(err, io.EOF) {
		return "", io.ErrUnexpectedEOF
	}
	if p.beforeCommit != nil && !p.beforeCommit() {
		return "", landirect.ErrUnreachable
	}
	size := int64(len(b))
	_, _, _, err = p.db.CommitHistory(ctx, store.HistoryItem{
		ID: id, Kind: "text", OriginKind: "remote", CreatedMs: time.Now().UnixMilli(), TotalBytes: size,
		Parts: []store.HistoryPart{{Kind: "rep", MIME: "text/plain", Size: size, Inline: b}},
	}, nil, nil)
	if err != nil {
		return "", err
	}
	p.commits.Add(1)
	if p.afterCommit != nil {
		p.afterCommit()
	}
	return rpc.OutcomeCommit, nil
}

type fixtureSource struct {
	data  []byte
	reads atomic.Int64
}

func (s *fixtureSource) Authorize(_ context.Context, a rpc.Authorize) (rpc.SendGrant, error) {
	return rpc.SendGrant{GrantID: fixtureID("send-" + a.DispatchID), StateRevision: 1}, nil
}

func (s *fixtureSource) OpenPart(context.Context, string, int) (io.ReadCloser, error) {
	return io.NopCloser(&fixtureReader{src: s, Reader: bytes.NewReader(s.data)}), nil
}

func (*fixtureSource) ReportProgress(context.Context, rpc.SendProgress) error { return nil }

type fixtureReader struct {
	src *fixtureSource
	*bytes.Reader
}

func (r *fixtureReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	r.src.reads.Add(int64(n))
	return n, err
}

func (s *fixtureSource) send(ctx context.Context, link *duplex, id string) (rpc.SendResult, error) {
	m := rpc.Clip{
		WireID: id, Origin: "fixture", Hash: fmt.Sprintf("%x", sha256.Sum256(s.data)),
		Parts: []rpc.ClipPart{{Kind: "representation", MIME: "text/plain", Size: rpc.U64(len(s.data))}},
	}
	return link.send(ctx, rpc.Send{DispatchID: id, Clip: m}, s, nil)
}

type candidate struct {
	wire.LANEndpoint
	Binding
}

func (c candidate) sameCredential(other candidate) bool {
	return c.CertFP == other.CertFP && c.Binding == other.Binding
}

// A fixture listener scopes streams to the active connection generation.
type fixtureListener struct {
	endpoint *landirect.ControlEndpoint
	ctx      context.Context
	cancel   context.CancelFunc
}

// Only local stage names and bounded reason codes cross the setup boundary.
type setupFailure struct{ stage, reason string }

func (f *setupFailure) Error() string { return f.stage + ": " + f.reason }
func (f *setupFailure) Unwrap() error { return landirect.ErrUnreachable }

// The isolated clip fixture dials pinned endpoints without starting discovery.
// Production accepts streams only from the socket that proved the binding.
type fixtureRuntime struct {
	mu       sync.Mutex
	receiver *fixturePeer

	listener   *fixtureListener
	candidates map[string]candidate
	links      []*duplex
	stopped    chan struct{}
	accepted   chan *duplex
}

func (r *fixtureRuntime) authorized(peer string, c candidate) bool {
	return r.authorizationFailure(peer, c) == ""
}

func (r *fixtureRuntime) authorizationFailure(peer string, c candidate) string {
	if c.ExpiresAtMS <= time.Now().UnixMilli() {
		return "candidate_expired"
	}
	current, ok := r.receiver.Trusted(peer)
	if !ok || current != c.Binding {
		return "not_authorized"
	}
	return ""
}

func (r *fixtureRuntime) bind(gen *fixtureListener, raw net.Conn, peer string, c candidate, incoming bool) (*duplex, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.listener != gen || gen.ctx.Err() != nil {
		return nil, &setupFailure{"bind", "no_listener"}
	}
	if !r.candidates[peer].sameCredential(c) {
		return nil, &setupFailure{"bind", "credential_changed"}
	}
	if reason := r.authorizationFailure(peer, c); reason != "" {
		return nil, &setupFailure{"bind", reason}
	}
	lifetime, cancel := context.WithDeadline(gen.ctx, time.UnixMilli(c.ExpiresAtMS))
	d := &duplex{ctx: lifetime, cancel: cancel, peer: peer, binding: c.Binding, current: func() bool { return r.authorized(peer, c) }, receiver: r.receiver}
	if err := d.bind(raw, incoming); err != nil {
		cancel()
		return nil, &setupFailure{"bind", "mux_failed"}
	}
	r.links = append(r.links, d)
	return d, nil
}

func (p *fixturePeer) start(t *testing.T) *fixtureRuntime {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	p.db = db
	p.paused = make(chan struct{})
	p.resume = make(chan struct{})
	t.Cleanup(func() { _ = db.Close() })
	rt, err := startClips(p)
	if err != nil {
		t.Fatal("LAN endpoint unavailable")
	}
	t.Cleanup(rt.stop)
	return rt
}

func (r *fixtureRuntime) installHint(peer string, hint candidate) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.candidates[peer] = hint
}

func (r *fixtureRuntime) approve(peer string, other *fixtureRuntime) {
	ep := other.listener.endpoint
	r.installHint(peer, candidate{
		wire.LANEndpoint{Addrs: ep.Addrs()[:1], CertFP: ep.Fingerprint(), ExpiresAtMS: ep.Expires().UnixMilli()},
		Binding{ID: peer, Revision: 1},
	})
}

// Use an otherwise eligible private address outside every connected subnet.
// Never attempt a connection to an arbitrary on-link host.
func offLinkHint(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal("cannot inspect subnets")
	}
	for _, hint := range []string{"[fd00:3316::1]:1", "172.28.0.1:1", "10.0.0.1:1", "192.168.0.1:1"} {
		target := netip.MustParseAddrPort(hint)
		onLink := false
		for _, a := range addrs {
			if subnet, err := netip.ParsePrefix(a.String()); err == nil && subnet.Contains(target.Addr()) {
				onLink = true
				break
			}
		}
		if !onLink && wire.ValidLANAddress(target) {
			return hint
		}
	}
	t.Fatal("no off-link fixture available")
	return ""
}

// Compare against the one-shot handshake. Only the isolated fixture speaks
// the retired protocols, so incompatible ALPNs must still fail here.
const (
	oneShotALPN      = "unic-lan-control/1"
	experimentalALPN = "unic-lan-clip-experimental/1"
)

func controlSetup(ctx context.Context, t *testing.T, experimental *landirect.ControlEndpoint) time.Duration {
	t.Helper()
	left, err := landirect.NewControlEndpoint(oneShotALPN)
	if err != nil {
		t.Fatal("control sender unavailable")
	}
	defer func() { _ = left.Close() }()
	right, err := landirect.NewControlEndpoint(oneShotALPN)
	if err != nil {
		t.Fatal("control receiver unavailable")
	}
	defer func() { _ = right.Close() }()
	right.Serve(func(pin string) bool { return pin == left.Fingerprint() || pin == experimental.Fingerprint() }, func(net.Conn, string) {})
	if conn, _ := experimental.Dial(ctx, right.Addrs()[:1], right.Fingerprint()); conn != nil {
		t.Fatal("mixed ALPN accepted")
	}
	start := time.Now()
	conn, _ := left.Dial(ctx, right.Addrs()[:1], right.Fingerprint())
	elapsed := time.Since(start)
	if conn == nil {
		t.Fatal("control setup failed")
	}
	_ = conn.Close()
	return elapsed
}

func expectSetupFailure(ctx context.Context, t *testing.T, r *fixtureRuntime, peer, stage, reason string) {
	t.Helper()
	start := time.Now()
	d, err := r.connect(ctx, peer)
	var failure *setupFailure
	if d != nil || !errors.Is(err, landirect.ErrUnreachable) || !errors.As(err, &failure) || failure.stage != stage || failure.reason != reason || err.Error() != stage+": "+reason {
		t.Fatalf("unexpected LAN setup result for %s/%s", stage, reason)
	}
	t.Logf("stage=%s reason=%s elapsed_us=%d", stage, reason, time.Since(start).Microseconds())
}

// Withdraw trust after route selection while the authenticated socket is opening.
func TestIndependentLANRevocation(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires a private LAN interface")
	}
	a, b := &fixturePeer{remote: "b"}, &fixturePeer{remote: "a"}
	x, y := a.start(t), b.start(t)
	x.approve("b", y)
	y.approve("a", x)
	a.revokeAfterRoute.Store(true)
	expectSetupFailure(t.Context(), t, x, "b", "bind", "not_authorized")
	if a.commits.Load()+b.commits.Load() != 0 {
		t.Fatal("revoked binding committed")
	}
}

func TestIndependentLAN(t *testing.T) {
	runIndependentLAN(t)
}

func runIndependentLAN(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("requires a private LAN interface")
	}
	for _, initiator := range []string{"a", "b"} {
		t.Run(initiator, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			baseline := runtime.NumGoroutine()
			a, b := &fixturePeer{remote: "b"}, &fixturePeer{remote: "a"}
			start := time.Now()
			x, y := a.start(t), b.start(t)
			startup := time.Since(start)
			x.approve("b", y)
			y.approve("a", x)
			if initiator == "b" {
				x, y = y, x
				a, b = b, a
			}
			ep := x.listener.endpoint
			expectSetupFailure(ctx, t, x, "unknown", "route", "no_candidate")
			_, good, _ := x.route(a.remote)
			hint := good
			hint.Addrs = []string{offLinkHint(t)}
			x.installHint(a.remote, hint)
			expectSetupFailure(ctx, t, x, a.remote, "dial", "no_subnet")
			hint = good
			hint.CertFP = ep.Fingerprint()
			x.installHint(a.remote, hint)
			expectSetupFailure(ctx, t, x, a.remote, "dial", "tls_identity")
			hint = good
			hint.ExpiresAtMS = time.Now().Add(-time.Second).UnixMilli()
			x.installHint(a.remote, hint)
			expectSetupFailure(ctx, t, x, a.remote, "route", "candidate_expired")
			x.installHint(a.remote, good)
			control := controlSetup(ctx, t, ep)
			before := time.Now()
			out, err := x.connect(ctx, a.remote)
			if err != nil {
				t.Fatal("setup failed", err)
			}
			var in *duplex
			select {
			case in = <-y.accepted:
			case <-ctx.Done():
				t.Fatal("missing inbound session")
			}
			t.Logf("start_us=%d control_us=%d setup_us=%d", startup.Microseconds(), control.Microseconds(), time.Since(before).Microseconds())
			b.reject.Store(true)
			denied := &fixtureSource{data: []byte("denied")}
			result, err := denied.send(ctx, out, "denied")
			if err != nil || result.ReceiptStage != rpc.ReceiptRemoteDiscarded || denied.reads.Load() != 0 || b.commits.Load() != 0 {
				t.Fatal("rejection did not precede body")
			}
			b.reject.Store(false)
			send := func(link *duplex, to *fixturePeer, id string) {
				t.Helper()
				src := &fixtureSource{data: bytes.Repeat([]byte(fixtureID(id)), 16)}
				then := time.Now()
				res, err := src.send(ctx, link, id)
				if err != nil || res.ReceiptStage != rpc.ReceiptRemoteReceived {
					t.Fatal("missing commit receipt", id)
				}
				elapsed := time.Since(then)
				row, err := to.db.GetHistory(fixtureID("receive-"+id), 0, true)
				if err != nil || len(row.Parts) != 1 || !bytes.Equal(row.Parts[0].Inline, src.data) {
					t.Fatal("stored text mismatch")
				}
				t.Logf("transfer=%s receipt_us=%d", id, elapsed.Microseconds())
			}
			send(out, b, "forward")
			send(in, a, "reverse")
			large := &fixtureSource{data: make([]byte, 8<<20)}
			body, abort := context.WithCancel(ctx)
			defer abort()
			done := make(chan error, 1)
			go func() { _, err := large.send(body, out, "large"); done <- err }()
			select {
			case <-b.paused:
			case <-ctx.Done():
				t.Fatal("body stalled")
			}
			send(out, b, "parallel")
			send(in, a, "parallel-reverse")
			then := time.Now()
			abort()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("cancelled transfer succeeded")
				}
			case <-ctx.Done():
				t.Fatal("cancel timed out")
			}
			close(b.resume)
			if large.reads.Load() < 1<<20 || large.reads.Load() >= int64(len(large.data)) {
				t.Fatal("unbounded body read")
			}
			t.Logf("cancel_us=%d source_bytes=%d", time.Since(then).Microseconds(), large.reads.Load())
			send(out, b, "after-cancel")
			// Exercise both expiry and explicit shutdown on a live duplex.
			x.mu.Lock()
			x.listener.cancel()
			x.mu.Unlock()
			select {
			case <-x.stopped:
			case <-ctx.Done():
				t.Fatal("generation shutdown stalled")
			}
			x.stop()
			y.stop()
			expectSetupFailure(ctx, t, x, a.remote, "route", "no_listener")
			if x.listener != nil || y.listener != nil || !out.mux.IsClosed() || !in.mux.IsClosed() {
				t.Fatal("listener or session retained")
			}
			if a.commits.Load() != 2 || b.commits.Load() != 3 || len(out.conns)+len(in.conns) != 0 {
				t.Fatal("unexpected commits or active streams")
			}
			_ = a.db.Close()
			_ = b.db.Close()
			deadline := time.Now().Add(time.Second)
			for runtime.NumGoroutine() > baseline && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if runtime.NumGoroutine() > baseline {
				t.Fatal("workers still active after stop")
			}
			t.Logf("commits=5 receipts=5 cancelled=1 denied=1 streams_after_stop=0 workers_before=%d workers_after=%d", baseline, runtime.NumGoroutine())
		})
	}
}

func (p *fixturePeer) ClipReceived(peer, id, view string) bool {
	return p.lookup != nil && p.lookup(peer, id, view)
}

// The original isolated stream fixture supplies its own endpoint and pin.
func (r *fixtureRuntime) stopListener() {
	if rt := r.listener; rt != nil {
		r.listener = nil
		rt.cancel()
		_ = rt.endpoint.Close()
	}

}

func (r *fixtureRuntime) resolvePin(rt *fixtureListener, pin string) (string, candidate, bool) {
	r.mu.Lock()
	if r.listener != rt {
		r.mu.Unlock()
		return "", candidate{}, false
	}
	var peer string
	var c candidate
	for id, entry := range r.candidates {
		if entry.CertFP != pin {
			continue
		}
		if peer != "" {
			r.mu.Unlock()
			return "", candidate{}, false
		}
		peer, c = id, entry
	}
	r.mu.Unlock()
	return peer, c, peer != "" && r.authorized(peer, c)
}

func (r *fixtureRuntime) route(peer string) (*fixtureListener, candidate, string) {
	r.mu.Lock()
	rt, c := r.listener, r.candidates[peer]
	r.mu.Unlock()
	switch {
	case rt == nil:
		return nil, candidate{}, "no_listener"
	case c.CertFP == "":
		return nil, candidate{}, "no_candidate"
	}
	if failure := r.authorizationFailure(peer, c); failure != "" {
		return nil, candidate{}, failure
	}
	return rt, c, ""
}

func startClips(receiver *fixturePeer) (*fixtureRuntime, error) {
	ep, err := landirect.NewControlEndpoint(experimentalALPN)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithDeadline(context.Background(), ep.Expires())
	gen := &fixtureListener{endpoint: ep, ctx: ctx, cancel: cancel}
	r := &fixtureRuntime{
		receiver: receiver, stopped: make(chan struct{}),
		accepted: make(chan *duplex),
	}
	r.listener = gen
	r.candidates = make(map[string]candidate)

	// Expiry and explicit stop share one shutdown path. Detach before
	// waiting so no new session or sender can register after shutdown.
	context.AfterFunc(ctx, func() {
		r.mu.Lock()
		r.stopListener()
		clear(r.candidates)
		r.mu.Unlock()
		for _, d := range r.links {
			d.stopApproved()
		}
		close(r.stopped)
	})
	ep.Serve(func(pin string) bool {
		_, _, ok := r.resolvePin(gen, pin)
		return ok
	}, func(raw net.Conn, pin string) {
		peer, c, ok := r.resolvePin(gen, pin)
		if !ok {
			return
		}
		d, err := r.bind(gen, raw, peer, c, true)
		if err != nil {
			return
		}
		defer d.running.Done()
		timer := time.NewTimer(controlTimeout)
		defer timer.Stop()
		select {
		case r.accepted <- d:
			d.serve()
		case <-timer.C:
			_ = d.mux.Close()
		case <-ctx.Done():
			_ = d.mux.Close()
		}
	})
	return r, nil
}

func (r *fixtureRuntime) stop() {
	r.mu.Lock()
	if r.listener != nil {
		r.listener.cancel()
	}
	r.mu.Unlock()
	<-r.stopped
}

func (r *fixtureRuntime) connect(ctx context.Context, peer string) (*duplex, error) {
	gen, c, reason := r.route(peer)
	if gen == nil {
		return nil, &setupFailure{"route", reason}
	}
	raw, reason := gen.endpoint.Dial(ctx, c.Addrs, c.CertFP)
	if raw == nil {
		return nil, &setupFailure{"dial", reason}
	}
	d, err := r.bind(gen, raw, peer, c, false)
	if err != nil {
		_ = raw.Close()
		return nil, err
	}
	go func() { defer d.running.Done(); d.serve() }()
	return d, nil
}
