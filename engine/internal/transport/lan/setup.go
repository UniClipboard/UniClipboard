package lan

import (
	"context"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/landirect"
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

// SetupResult retains the absolute deadline across independent LAN and
// ordinary LAN candidates for the same device. Other peers remain unaffected.
type SetupResult struct {
	Deadline time.Time
	Denied   bool
}

// Join only concrete attempts. All candidates share one deadline. An
// unavailable listener may fall through to ordinary routing. Failed proof
// must exclude that device from every other backend in this submission.
func (s *Sessions) Join(ctx context.Context, devices []api.DeviceID, exclude api.DeviceID, budget time.Duration) map[string]SetupResult {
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
	until, _ := deadline.Deadline()
	results := make(map[string]SetupResult, len(waiting))
	for id, attempt := range waiting {
		outcome := SetupResult{Deadline: until}
		select {
		case <-attempt.done:
			outcome.Denied = attempt.denied
		default:
		}
		results[id] = outcome
	}
	return results
}

// Suspension retains only live primaries. Android startup takes a one-shot
// snapshot of existing grant identities before the first run.
// This window owns no network hints, sessions, clipboard data or timers.
type resumeWindow struct {
	grants  map[string]Binding
	until   time.Time
	startup bool
	claimed bool
}

// BeginStartup takes ownership of grants. Activation cannot reset its deadline.
func (s *Sessions) BeginStartup(grants map[string]Binding, until time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.returning = &resumeWindow{grants: grants, until: until, startup: true}
}

func (s *Sessions) Suspend() {
	s.mu.Lock()
	defer s.mu.Unlock()
	var grants map[string]Binding
	for id, link := range s.active {
		if link.ctx.Err() != nil || link.mux.IsClosed() {
			continue
		}
		if grants == nil {
			grants = make(map[string]Binding, len(s.active))
		}
		grants[id] = link.Binding()
	}
	s.stopLocked("")
	if len(grants) > 0 {
		s.returning = &resumeWindow{grants: grants}
	}
}

func (s *Sessions) Resume() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w := s.returning; w != nil && w.until.IsZero() {
		w.until = time.Now().Add(landirect.DialTimeout)
	}
}

// ClaimResumeDeadline consumes the startup exception even if the first
// automatic copy already has a route. Warm returns share the same deadline.
// Expire it lazily so an idle host does not schedule background work.
func (s *Sessions) ClaimResumeDeadline() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w := s.returning; w != nil && !w.until.IsZero() {
		if !time.Now().Before(w.until) {
			s.returning = nil
		} else if !w.claimed {
			w.claimed = w.startup
			return w.until
		}
	}
	return time.Time{}
}

// ResumeSnapshot joins normal authentication without starting discovery.
// Never accept a new grant or cross into the next foreground run.
func (s *Sessions) ResumeSnapshot(ctx context.Context, until time.Time) map[string]Binding {
	wait, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	for wait.Err() == nil && time.Now().Before(until) {
		w := s.returning
		if w == nil || w.until != until {
			return nil
		}
		var links map[string]Binding
		for peer, link := range s.active {
			if grant, ok := w.grants[peer]; ok && grant == link.Binding() {
				if links == nil {
					links = make(map[string]Binding)
				}
				links[peer] = grant
			}
		}
		if len(links) > 0 {
			return links
		}
		if s.changed == nil {
			s.changed = make(chan struct{})
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-changed:
		case <-wait.Done():
		}
		s.mu.Lock()
	}
	return nil
}
