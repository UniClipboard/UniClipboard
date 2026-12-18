package lan

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/transport/lan/discovery"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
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
	discovery.Remember(raw, id, rev)
	return d, nil
}

func (d *duplex) stopApproved() {
	d.rt.mu.Lock()
	d.rt.listener = nil
	d.generation.cancel()
	d.rt.mu.Unlock()
	d.rt.running.Wait()
}

// Approved carries ordinary clipboard streams on a single proven socket.
type Approved struct {
	*duplex
	sessions   *Sessions
	preferred  bool
	transcript [32]byte
}

func (a *Approved) Peer() string          { return a.peer }
func (a *Approved) Binding() Binding      { return a.credential.Binding }
func (a *Approved) Done() <-chan struct{} { return a.generation.ctx.Done() }
func (a *Approved) Cancel()               { a.generation.cancel() }
func (a *Approved) Stop()                 { a.stopApproved() }
func (a *Approved) StopFiles() {
	a.rt.mu.Lock()
	defer a.rt.mu.Unlock()
	a.rt.stopFileClips()
}

func (a *Approved) Authorized() bool {
	return a.generation.ctx.Err() == nil && !a.mux.IsClosed() && a.rt.authorized(a.peer, a.credential)
}

func (a *Approved) SendClip(ctx context.Context, msg rpc.Send, src plugin.SendSource, authorized func() bool) (rpc.SendResult, error) {
	result, err := a.send(ctx, msg, src)
	if err == nil || ctx.Err() != nil || !authorized() || a.sessions == nil {
		return result, err
	}
	query, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	if next := a.replacement(query); next != nil && next.confirmClip(query, msg.Clip) {
		result.ReceiptStage = rpc.ReceiptRemoteReceived
		return result, nil
	}
	return result, err
}

// Only a distinct, freshly authenticated session under the same grant can
// recover a receipt. The original payload is never passed to the new stream.
func (a *Approved) replacement(ctx context.Context) *Approved {
	s := a.sessions
	for ctx.Err() == nil {
		s.mu.Lock()
		next := s.active[a.peer]
		if next != nil && next != a {
			s.mu.Unlock()
			if next.Binding() != a.Binding() || !next.Authorized() {
				return nil
			}
			return next
		}
		if s.changed == nil {
			s.changed = make(chan struct{})
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil
		case <-changed:
		}
	}
	return nil
}

func (a *Approved) confirmClip(ctx context.Context, clip rpc.Clip) bool {
	c := a.open(ctx)
	if c == nil {
		return false
	}
	defer a.rt.running.Done()
	defer c.release()
	return c.confirm(ctx, clip.WireID, &clip.Hash)
}
