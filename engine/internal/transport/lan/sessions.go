package lan

import (
	"context"
	"maps"
	"sync"

	"github.com/uniclipboard/unic/internal/landirect"
)

// Sessions owns authenticated sockets for one Engine. Device projections can
// hold the runtime lock. Never wait for workers or call Delivery under mu.
type Sessions struct {
	mu     sync.Mutex
	active map[string]*Approved
}

func (s *Sessions) Connected(peer string) bool {
	s.mu.Lock()
	link := s.active[peer]
	s.mu.Unlock()
	return link != nil && link.Authorized()
}

func (s *Sessions) Snapshot() map[string]*Approved {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.active)
}

func (s *Sessions) Stop(peer string) {
	s.mu.Lock()
	defer s.mu.Unlock()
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
	for _, link := range s.active {
		link.StopFiles()
	}
}

// Start registers the connection under the caller's runtime admission lock.
// Serve must run after the caller releases that lock.
func (s *Sessions) Start(ctx context.Context, session approvedSession, receiver clipReceiver) (*Approved, error) {
	d, err := startApproved(ctx, session, receiver)
	if err != nil {
		return nil, err
	}
	link := &Approved{d}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil {
		s.active = make(map[string]*Approved)
	}
	if old := s.active[link.Peer()]; old != nil {
		old.Cancel()
	}
	s.active[link.Peer()] = link
	return link, nil
}

func (s *Sessions) Serve(ctx context.Context, link *Approved, ready func()) error {
	defer link.Stop()
	defer func() {
		s.mu.Lock()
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
