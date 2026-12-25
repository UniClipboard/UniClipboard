package discovery

import (
	"context"
	"log/slog"
	"net/netip"
	"sync/atomic"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
)

// Presence owns the listener across pairing, authorized recognition and
// browser restarts. A new network generation never inherits the old Link.
type Presence struct {
	*Link
	Endpoint *landirect.PeerEndpoint
	mdns     *MDNS
	window   atomic.Pointer[Window]
	access   atomic.Pointer[landirect.PeerAccess]
}

func Listen(ctx context.Context, local *identity.Identity, logger *slog.Logger) (*Presence, error) {
	iface, prefix, err := landirect.PairingLink()
	if err != nil {
		logFailure(ctx, logger, "link", netip.Addr{}, err)
		return nil, err
	}
	ep, err := landirect.NewPeerEndpointOn(ctx, local, prefix.Addr())
	if err != nil {
		logFailure(ctx, logger, "listener", prefix.Addr(), err)
		return nil, err
	}
	addr, err := netip.ParseAddrPort(ep.Addrs()[0])
	if err != nil {
		_ = ep.Close()
		logFailure(ctx, logger, "listener", prefix.Addr(), err)
		return nil, err
	}
	link := New(ctx, prefix)
	link.logger = logger
	return &Presence{Link: link, Endpoint: ep, mdns: &MDNS{Interface: iface, Endpoint: addr, Authorized: true, logger: logger}}, nil
}

func (p *Presence) Current() bool {
	iface, prefix, err := landirect.PairingLink()
	return err == nil && prefix == p.prefix && iface.Index == p.mdns.Interface.Index && iface.Name == p.mdns.Interface.Name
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
		if w == nil || !c.PairUntil.Equal(w.until) {
			return
		}
		select {
		case w.accept <- c:
			<-w.finished
		case <-w.review.Done():
		}
	})
}

// AdvertiseAuthorized is independent of local browsing demand.
func (p *Presence) AdvertiseAuthorized(ctx context.Context) error { return p.Advertise(ctx, p.mdns) }

func (p *Presence) Browse(ctx context.Context) error {
	return p.Run(ctx, p.mdns.browser())
}

func (m *MDNS) browser() Source {
	if landirect.HasNativeBrowser() {
		return Native{Interface: m.Interface.Name, logger: m.logger, address: m.Endpoint.Addr()}
	}
	return m
}
