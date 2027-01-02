package lan

import (
	"bytes"
	"context"
	"sync"

	"github.com/uniclipboard/unic/internal/landirect"
)

// Sessions owns authenticated sockets for one Engine. Device projections can
// hold the runtime lock. Never wait for workers or call Delivery under mu.
type Sessions struct {
	mu        sync.Mutex
	changed   chan struct{}
	active    map[string]*Approved
	retiring  map[*Approved]struct{}
	pending   map[string]*setup
	returning *resumeWindow
}

func (s *Sessions) current(peer string) *Approved {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active[peer]
}

func (s *Sessions) Connected(peer string) bool {
	link := s.current(peer)
	return link != nil && link.Authorized()
}

// Current permits a different connection only within the same authorization.
func (s *Sessions) Current(peer string, expected Binding) *Approved {
	link := s.current(peer)
	if link == nil || link.Binding() != expected || !link.Authorized() {
		return nil
	}
	return link
}

func (s *Sessions) Snapshot() map[string]Binding {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.active) == 0 {
		return nil
	}
	bindings := make(map[string]Binding, len(s.active))
	for id, link := range s.active {
		bindings[id] = link.Binding()
	}
	return bindings
}

func (s *Sessions) Stop(peer string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked(peer)
}

func (s *Sessions) stopLocked(peer string) {
	if w := s.returning; w != nil {
		delete(w.grants, peer)
		if peer == "" || len(w.grants) == 0 {
			s.returning = nil
		}
		s.notifyLocked()
	}
	for id, attempt := range s.pending {
		if peer == "" || peer == id {
			delete(s.pending, id)
			attempt.denied = true
			close(attempt.done)
		}
	}
	for link := range s.retiring {
		if peer == "" || link.Peer() == peer {
			link.Cancel()
		}
	}
	for id, link := range s.active {
		if peer == "" || peer == id {
			delete(s.active, id)
			link.Cancel()
		}
	}
}

func (s *Sessions) StopFiles() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for link := range s.retiring {
		link.StopFiles()
	}
	for _, link := range s.active {
		link.StopFiles()
	}
}

// Start registers the connection under the caller's runtime admission lock.
// Serve must run after the caller releases that lock.
func (s *Sessions) Start(ctx context.Context, session approvedSession, receiver clipReceiver, self string) (*Approved, error) {
	d, err := startApproved(ctx, session, receiver)
	if err != nil {
		return nil, err
	}
	raw, incoming := session.Socket()
	link := &Approved{sessions: s, probeGrant: session.ProbeGrant, duplex: d, preferred: (self < d.peer) != incoming, transcript: raw.Transcript}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil {
		s.active = make(map[string]*Approved)
	}
	if old := s.active[link.Peer()]; old != nil {
		switch {
		case old.Binding() != link.Binding() || old.ctx.Err() != nil || old.mux.IsClosed():
			old.Cancel()
		case old.precedes(link):
			s.retire(link)
			return link, nil
		default:
			s.retire(old)
		}
	}
	s.active[link.Peer()] = link
	s.notifyLocked()
	return link, nil
}

func (s *Sessions) notifyLocked() {
	if s.changed != nil {
		close(s.changed)
		s.changed = nil
	}
}

func (s *Sessions) Serve(ctx context.Context, link *Approved, ready func()) error {
	defer link.Stop()
	defer func() {
		s.mu.Lock()
		delete(s.retiring, link)
		if s.active[link.Peer()] == link {
			delete(s.active, link.Peer())
		}
		s.mu.Unlock()
	}()
	if !link.Authorized() {
		return landirect.ErrUnreachable
	}
	if ready != nil {
		ready()
	}
	<-link.Done()
	return ctx.Err()
}

// The signed transcript includes both challenges and the TLS exporter. It is
// identical at both ends, even when two dials have the same initiator.
func (a *Approved) precedes(b *Approved) bool {
	if a.preferred != b.preferred {
		return a.preferred
	}
	return bytes.Compare(a.transcript[:], b.transcript[:]) < 0
}

// Fence new streams under the same lock used by attach. Already admitted
// streams keep their credentials and remain subject to immediate revocation.
func (s *Sessions) retire(link *Approved) {
	r := link.duplex
	r.mu.Lock()
	defer r.mu.Unlock()
	r.retired = true
	if len(r.conns) == 0 {
		link.Cancel()
		return
	}
	if s.retiring == nil {
		s.retiring = make(map[*Approved]struct{})
	}
	s.retiring[link] = struct{}{}
	r.drained = link.Cancel
}
