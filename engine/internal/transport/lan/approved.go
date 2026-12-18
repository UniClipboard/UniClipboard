package lan

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/transport/lan/discovery"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/wire"
)

type approvedSession interface {
	Socket() (*landirect.PeerConn, bool)
	Binding() (string, uint64)
	Current() bool
}

// A proven peer uses the existing phase 2 clip framing on the socket that
// completed readiness. No second dial, announcement or pin lookup is needed.
type approvedPeer struct {
	session approvedSession
	peer    string
	binding Binding
}

func (p approvedPeer) Trusted(peer string) (Binding, bool) {
	return p.binding, peer == p.peer && p.session.Current()
}

func startApproved(ctx context.Context, session approvedSession, receiver clipReceiver) (*duplex, error) {
	raw, incoming := session.Socket()
	id, rev := session.Binding()
	if rev == 0 || !session.Current() {
		return nil, landirect.ErrUnreachable
	}
	peer := identity.DeviceID(raw.Key)
	binding := Binding{ID: id, Revision: rev}
	c := candidate{wire.LANEndpoint{ExpiresAtMS: raw.Expires.UnixMilli()}, binding}
	lifetime, cancel := context.WithDeadline(ctx, raw.Expires)
	gen := &Listener{ctx: lifetime, cancel: cancel}
	r := &clipRuntime{receiver: receiver}
	r.listener = gen
	r.trust = approvedPeer{session: session, peer: peer, binding: binding}
	r.candidates = map[string]candidate{peer: c}
	r.conns = make(map[*Conn]struct{})
	d, err := r.bind(gen, raw, peer, c, incoming)
	if err != nil {
		cancel()
		return nil, err
	}
	go func() {
		defer r.running.Done()
		defer cancel()
		d.serve()
	}()
	if !incoming {
		discovery.Remember(raw, id, rev)
	}
	return d, nil
}

func (d *duplex) stopApproved() {
	d.rt.mu.Lock()
	d.rt.listener = nil
	d.generation.cancel()
	d.rt.mu.Unlock()
	d.rt.running.Wait()
}
