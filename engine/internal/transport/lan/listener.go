package lan

import (
	"context"
	"net"
	"slices"
	"time"

	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/wire"
)

type candidate struct {
	wire.LANEndpoint
	Binding
}

func (c candidate) sameCredential(other candidate) bool {
	return c.CertFP == other.CertFP && c.Binding == other.Binding
}

func (t *connections) authorized(peer string, c candidate) bool {
	return t.authorizationFailure(peer, c) == ""
}

func (t *connections) authorizationFailure(peer string, c candidate) string {
	if c.ExpiresAtMS <= time.Now().UnixMilli() {
		return "candidate_expired"
	}
	current, ok := t.trust.Trusted(peer)
	if !ok || current != c.Binding {
		return "not_authorized"
	}
	return ""
}

// Coalesce both directions of an exchange without blocking a session reader.
// A new listener never inherits a pending announcement from its predecessor.
type exchange struct {
	announceOn   string
	introducedOn string
	candidate    candidate
}

// Listener is an opaque generation for a batch of introductions.
// A delayed startup announcement may only use its original generation.
type Listener struct {
	endpoint *landirect.ControlEndpoint
	ctx      context.Context
	cancel   context.CancelFunc
	wake     chan struct{}
	pending  map[string]exchange
}

// Reconcile runs under the host lifecycle lock. Only changes to eligible
// local interfaces invalidate introductions. A key rotation preserves them.
func (t *Transport) Reconcile(enabled, networkChanged bool) {
	if t.endpoints == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if rt := t.listener; rt != nil {
		if !enabled || networkChanged && rt.endpoint.InterfacesChanged() {
			t.stopListener()
			clear(t.candidates)
		} else if rt.ctx.Err() != nil || !time.Now().Before(rt.endpoint.Expires()) {
			t.stopListener()
		}
	}
	if enabled && t.listener == nil {
		t.startListener()
	}
}

func (t *Transport) startListener() {
	ep, err := landirect.NewControlEndpoint()
	if err != nil {
		return
	}
	ctx, cancel := context.WithDeadline(context.Background(), ep.Expires())
	rt := &Listener{endpoint: ep, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), pending: make(map[string]exchange)}
	t.listener = rt
	ep.Serve(func(pin string) bool {
		_, _, ok := t.resolvePin(rt, pin)
		return ok
	}, func(raw net.Conn, pin string) {
		peer, c, ok := t.resolvePin(rt, pin)
		if !ok {
			return
		}
		_, cancel := t.admit(context.Background())
		if cancel == nil {
			return
		}
		defer t.workers.Done()
		defer cancel()
		if conn := t.attach(rt, peer, c, raw, true); conn != nil {
			t.read(conn)
		}
	})
	t.workers.Go(func() { t.serveIntroductions(rt) })
}

func (t *connections) stopListener() {
	if rt := t.listener; rt != nil {
		t.listener = nil
		rt.cancel()
		_ = rt.endpoint.Close()
	}
	for c := range t.conns {
		c.close()
	}
}

func (t *Transport) serveIntroductions(rt *Listener) {
	for peer, session := range t.peers.Sessions() {
		t.Announce(rt, peer, session)
	}
	frame := wire.LANEndpoint{Addrs: rt.endpoint.Addrs(), CertFP: rt.endpoint.Fingerprint(), ExpiresAtMS: rt.endpoint.Expires().UnixMilli()}
	for {
		select {
		case <-rt.ctx.Done():
			t.mu.Lock()
			if t.listener == rt {
				t.stopListener()
				t.startListener()
			}
			t.mu.Unlock()
			return
		case <-rt.wake:
			t.flush(rt, frame)
		}
	}
}

func (t *Transport) flush(rt *Listener, frame wire.LANEndpoint) {
	t.mu.Lock()
	pending := rt.pending
	rt.pending = make(map[string]exchange)
	t.mu.Unlock()
	for peer, x := range pending {
		if x.introducedOn != "" && t.install(rt, peer, x) {
			x.announceOn = x.introducedOn
		}
		if x.announceOn == "" || rt.ctx.Err() != nil {
			continue
		}
		ctx, stop := context.WithTimeout(rt.ctx, controlTimeout)
		_ = t.endpoints.SendLANEndpoint(ctx, peer, x.announceOn, frame)
		stop()
	}
}

func (rt *Listener) queue(peer string, x exchange) {
	rt.pending[peer] = x
	select {
	case rt.wake <- struct{}{}:
	default:
	}
}

func (t *Transport) Announce(on *Listener, peer, session string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	rt := t.listener
	if rt == nil || on != nil && on != rt {
		return
	}
	x := rt.pending[peer]
	x.announceOn = session
	rt.queue(peer, x)
}

func (t *Transport) introduce(peer, session string, revision uint64, frame wire.LANEndpoint) {
	now := time.Now()
	if frame.ExpiresAtMS <= now.UnixMilli() || frame.ExpiresAtMS > now.Add(24*time.Hour+clockSkew).UnixMilli() {
		return
	}
	id := t.peers.Introduction(peer, session, revision)
	if id == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	rt := t.listener
	if rt == nil {
		return
	}
	if current, ok := t.LANDirectSession(peer); !ok || current != session {
		return
	}
	if frames := t.observers[peer]; frames != nil {
		// Replace a queued snapshot. Only this reader sends under the lock.
		select {
		case <-frames:
		default:
		}
		frames <- frame
		return
	}
	x := rt.pending[peer]
	x.introducedOn = session
	x.candidate = candidate{frame, Binding{ID: id, Revision: revision}}
	rt.queue(peer, x)
}

// Reply once to a changed introduction. A repeated frame cannot cause a loop.
func (t *Transport) install(rt *Listener, peer string, x exchange) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	newer := rt.pending[peer].introducedOn
	if t.listener != rt || newer != "" && newer != x.introducedOn || !t.authorized(peer, x.candidate) {
		return false
	}
	old, c := t.candidates[peer], x.candidate
	if old.sameCredential(c) && old.ExpiresAtMS == c.ExpiresAtMS && slices.Equal(old.Addrs, c.Addrs) {
		return false
	}
	t.candidates[peer] = c
	for conn := range t.conns {
		if conn.peer == peer && !conn.candidate.sameCredential(c) {
			conn.close()
		}
	}
	return true
}

func (t *connections) resolvePin(rt *Listener, pin string) (string, candidate, bool) {
	t.mu.Lock()
	if t.listener != rt {
		t.mu.Unlock()
		return "", candidate{}, false
	}
	var peer string
	var c candidate
	for id, entry := range t.candidates {
		if entry.CertFP != pin {
			continue
		}
		if peer != "" {
			t.mu.Unlock()
			return "", candidate{}, false
		}
		peer, c = id, entry
	}
	t.mu.Unlock()
	return peer, c, peer != "" && t.authorized(peer, c)
}

func (t *Transport) Candidates() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now().UnixMilli()
	var peers []string
	for peer, c := range t.candidates {
		if c.ExpiresAtMS > now {
			peers = append(peers, peer)
		}
	}
	return peers
}

func (t *Transport) CanSendClip() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.listener != nil
}

func (t *connections) route(peer string) (*Listener, candidate, string) {
	t.mu.Lock()
	rt, c := t.listener, t.candidates[peer]
	t.mu.Unlock()
	switch {
	case rt == nil:
		return nil, candidate{}, "no_listener"
	case c.CertFP == "":
		return nil, candidate{}, "no_candidate"
	}
	if failure := t.authorizationFailure(peer, c); failure != "" {
		return nil, candidate{}, failure
	}
	return rt, c, ""
}

func (t *Transport) Available(peer string) bool {
	rt, _, _ := t.route(peer)
	return rt != nil
}
