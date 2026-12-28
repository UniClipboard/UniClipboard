package discovery

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"os"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
)

// Presence owns the listener across pairing, authorized recognition and
// browser restarts. A new network generation never inherits the old Link.
type Presence struct {
	*Link
	Interface            landirect.PairingInterface
	retire               context.CancelFunc
	Endpoint             *landirect.PeerEndpoint
	mdns                 *MDNS
	window               atomic.Pointer[scanGate]
	access               atomic.Pointer[landirect.PeerAccess]
	retryAd, retryBrowse chan struct{}
}

func Listen(ctx context.Context, local *identity.Identity, logger *slog.Logger, nic landirect.PairingInterface) (*Presence, error) {
	iface, prefix := nic.Interface(), nic.Prefix
	ctx, retire := context.WithCancel(ctx)
	ep, err := landirect.NewPeerEndpointOn(ctx, local, prefix.Addr())
	if err != nil {
		logFailure(ctx, logger, "listener", prefix.Addr(), err)
		retire()
		return nil, err
	}
	addr, err := netip.ParseAddrPort(ep.Addrs()[0])
	if err != nil {
		_ = ep.Close()
		logFailure(ctx, logger, "listener", prefix.Addr(), err)
		retire()
		return nil, err
	}
	link := New(ctx, prefix)
	link.logger = logger
	return &Presence{Link: link, Interface: nic, retire: retire, Endpoint: ep, retryAd: make(chan struct{}), retryBrowse: make(chan struct{}), mdns: &MDNS{Interface: iface, Endpoint: addr, Authorized: true, logger: logger}}, nil
}

func (p *Presence) Active() bool { return p.ctx.Err() == nil }

func (p *Presence) Close() {
	p.mu.Lock()
	p.retire()
	p.mu.Unlock()
	_ = p.Endpoint.Close()
}

// An old window can finish starting after its replacement. Only replace an
// inactive owner, checking our own lifetime after reading the current owner.
func (p *Presence) install(w *scanGate) bool {
	for {
		old := p.window.Load()
		if !w.Open() || !p.Active() || (old != nil && old.Open()) {
			return false
		}
		if p.window.CompareAndSwap(old, w) {
			return true
		}
	}
}

func (p *Presence) SetAccess(a landirect.PeerAccess) { p.access.Store(&a) }

func (p *Presence) Serve(admitted func(*landirect.PeerConn)) {
	p.Endpoint.Serve(func() landirect.PeerAccess {
		var a landirect.PeerAccess
		if grants := p.access.Load(); grants != nil {
			a = *grants
		}
		if w := p.window.Load(); w != nil && w.review.Err() == nil {
			a.PairUntil = w.until
			a.PairScope = w.done
		}
		return a
	}, func(c *landirect.PeerConn) {
		if !p.Attach(c) {
			return
		}
		if !c.FirstContact {
			admitted(c)
			return
		}
		w := p.window.Load()
		if w == nil || !c.PairUntil.Equal(w.until) || c.PairScope != w.done || !p.Active() {
			return
		}
		select {
		case w.accept <- incoming{p, c}:
			<-w.finished
		case <-p.ctx.Done():
		case <-w.done:
		case <-w.review.Done():
		}
	})
}

// Backoff belongs to a single listener, browser or responder. Only an
// explicit refresh or network notification can retry a permission denial.
type Backoff struct{ delay time.Duration }

func (b *Backoff) Wait(ctx context.Context, wake <-chan struct{}, cause error) {
	var tick <-chan time.Time
	if !errors.Is(cause, os.ErrPermission) && !errors.Is(cause, socketDenied) {
		b.delay = min(30*time.Second, max(time.Second, 2*b.delay))
		tick = time.After(b.delay)
	}
	select {
	case <-ctx.Done():
	case <-wake:
		b.delay = 0
	case <-tick:
	}
}

// RetryDiscovery wakes only tasks that are waiting after a failure.
// A healthy source never consumes a wakeup or loses its observations.
func (p *Presence) RetryDiscovery() {
	for _, wake := range []chan struct{}{p.retryAd, p.retryBrowse} {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

func (p *Presence) maintain(ctx context.Context, stage string, wake <-chan struct{}, run func() error) {
	var retry Backoff
	for ctx.Err() == nil {
		start := time.Now()
		err := run()
		if err == nil || ctx.Err() != nil {
			return
		}
		if time.Since(start) >= 30*time.Second {
			retry = Backoff{}
		}
		retry.Wait(ctx, wake, err)
		p.trace(ctx, stage, "retry")
	}
}

// AdvertiseAuthorized is independent of local browsing demand.
func (p *Presence) AdvertiseAuthorized(ctx context.Context) {
	p.maintain(ctx, "advertise", p.retryAd, func() error {
		return p.Advertise(ctx, p.mdns)
	})
}

func (p *Presence) Browse(ctx context.Context) {
	p.maintain(ctx, "browse", p.retryBrowse, func() error {
		return p.Run(ctx, p.mdns.browser())
	})
}

func (m *MDNS) browser() Source {
	if landirect.HasNativeBrowser() {
		return Native{Interface: m.Interface.Name, logger: m.logger, address: m.Endpoint.Addr()}
	}
	return m
}
