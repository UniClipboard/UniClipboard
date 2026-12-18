package discovery

import (
	"context"
	"net"
	"net/netip"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
)

// Source zero is private to the current link. Both roles learn the same
// authenticated listener field, never an accepted socket's source port.
func Remember(c *landirect.PeerConn, binding string, revision uint64) {
	scoped, ok := c.Conn.(*scopedConn)
	if !ok || binding == "" || revision == 0 {
		return
	}
	remote, ok := scoped.RemoteAddr().(*net.TCPAddr)
	if !ok || c.RemoteListener == 0 {
		return
	}
	l := scoped.link
	peer := identity.DeviceID(c.Key)
	k := key{handle: peer}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ctx.Err() != nil {
		return
	}
	l.prune(time.Now())
	address := netip.AddrPortFrom(remote.AddrPort().Addr(), c.RemoteListener)
	if !landirect.DirectLANPeer(l.prefix, address) {
		return
	}
	if _, ok := l.hints[k]; !ok && len(l.hints) >= maxObservations {
		return
	}
	// A replacement must survive a failed older attempt to the same address.
	l.next++
	event := Event{Address: address, ExpectedID: peer}
	l.hints[k] = observation{Event: event, serial: l.next, ctx: l.ctx, binding: binding, revision: revision}
}

// RecentHint can only use paired recognition. Keep the raw address and the
// ordinary first-contact dial API private to discovery.
type RecentHint struct {
	hint     Hint
	Binding  string
	Revision uint64
}

// Recent looks up one selected peer. Recent listeners never appear in the
// anonymous scan or the nearby pairing view.
func (l *Link) Recent(peer string) (RecentHint, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(time.Now())
	k := key{handle: peer}
	o, ok := l.hints[k]
	return RecentHint{Hint{o.Event, l, k, o.serial}, o.binding, o.revision}, ok
}

// Discard removes only the failed generation of this private observation.
func (r RecentHint) Discard() {
	h := r.hint
	l := h.link
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hints[h.key].serial == h.serial {
		delete(l.hints, h.key)
	}
}

func (r RecentHint) Dial(ctx context.Context, ep *landirect.PeerEndpoint, rel landirect.Relationship) (*landirect.PeerConn, error) {
	h := r.hint
	if h.link == nil || identity.DeviceID(rel.Public) != h.ExpectedID || !h.link.attempts.Allow() {
		return nil, landirect.ErrUnreachable
	}
	return h.Dial(ctx, ep, landirect.PeerAccess{Recognize: []landirect.Relationship{rel}})
}
