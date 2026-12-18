package lan

import (
	"context"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/api"
)

// A setup is shared by scheduled sends and the network worker. No content,
// transfer grant or cancellation from an individual send belongs to it.
type setup struct {
	done   chan struct{}
	denied bool
}

// BeginSetup is called only for a known listener, never for a speculative
// browser wait. The owner completes the attempt after session registration.
func (s *Sessions) BeginSetup(peer string) func(bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		s.pending = make(map[string]*setup)
	}
	if s.pending[peer] != nil {
		return nil
	}
	attempt := &setup{done: make(chan struct{})}
	s.pending[peer] = attempt
	return func(denied bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.pending[peer] == attempt {
			delete(s.pending, peer)
			attempt.denied = denied
			close(attempt.done)
		}
	}
}

// Join only concrete attempts. All candidates share one deadline. An
// unavailable listener may fall through to ordinary routing. Failed proof
// must exclude that device from every other backend in this submission.
func (s *Sessions) Join(ctx context.Context, devices []api.DeviceID, exclude api.DeviceID, budget time.Duration) map[string]bool {
	s.mu.Lock()
	var waiting map[string]*setup
	for id, attempt := range s.pending {
		if s.active[id] != nil || id == string(exclude) || len(devices) > 0 && !slices.Contains(devices, api.DeviceID(id)) {
			continue
		}
		if waiting == nil {
			waiting = make(map[string]*setup)
		}
		waiting[id] = attempt
	}
	s.mu.Unlock()
	if len(waiting) == 0 {
		return nil
	}
	deadline, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	for _, attempt := range waiting {
		select {
		case <-attempt.done:
		case <-deadline.Done():
		}
	}
	// Collect every completed proof failure even when another peer timed out.
	var denied map[string]bool
	for id, attempt := range waiting {
		select {
		case <-attempt.done:
			if attempt.denied {
				if denied == nil {
					denied = make(map[string]bool)
				}
				denied[id] = true
			}
		default:
		}
	}
	return denied
}
