// Package commands coordinates inspection and explicit changes to bundled CLI
// commands. Only the host knows how to examine or modify the user's bin.
package commands

import (
	"context"
	"errors"
	"time"
)

var (
	ErrConflict       = errors.New("existing CLI command")
	ErrMissingBundle  = errors.New("bundled CLI pair unavailable")
	ErrManagedPackage = errors.New("package cannot expose its private CLI")
)

type Problem struct {
	Kind   error
	Detail string
}

func (p *Problem) Error() string { return p.Kind.Error() }
func (p *Problem) Unwrap() error { return p.Kind }

type Status struct {
	Bin string
	// Installed includes an incomplete installation that can be removed.
	Installed bool
	Complete  bool
}

type Action func(context.Context) (Status, error)

type Session struct {
	State
	Read, Install, Remove Action
	generation            uint64
}

// State is the comparable command status presented by a settings page.
type State struct {
	Status                                Status
	Managed, Missing, Conflict            bool
	Detail                                string
	WriteFailed                           bool
	Loaded, Loading, Mutating, Removing   bool
	FirstReadAt, ManualReadAt, MutatingAt time.Time
}

func (s *Session) Bind(read, install, remove Action) {
	*s = Session{Read: read, Install: install, Remove: remove, generation: s.generation + 1}
}

// A successful inspection stays valid across visits. Discard a pending
// inspection when the page closes. Explicit writes can finish in the background.
func (s *Session) Hide() {
	if s.Loading {
		s.generation++
		s.Loading, s.ManualReadAt = false, time.Time{}
	}
}

func (s *Session) Refresh(parent context.Context, post func(func()), now time.Time, manual bool, done func(failed bool)) {
	if s.Read == nil || s.Mutating || parent.Err() != nil || (!manual && s.Loaded) {
		return
	}
	if manual && s.ManualReadAt.IsZero() {
		s.ManualReadAt = now
	}
	if s.Loading {
		return
	}
	s.Loading = true
	if !s.Loaded {
		s.FirstReadAt = now
	}
	s.run(parent, post, s.Read, 5*time.Second, func(status Status, err error) {
		s.Loading, s.ManualReadAt = false, time.Time{}
		s.Loaded = true
		if err != nil && !knownProblem(err) {
			// A transient failure must not overwrite the last good result.
			done(true)
			return
		}
		s.accept(status, err)
		done(false)
	})
}

func (s *Session) Change(parent context.Context, post func(func()), now time.Time, remove bool, done func(success bool)) {
	if parent.Err() != nil || !s.Loaded || s.Loading || s.Mutating || s.Managed || (!remove && s.Missing) {
		return
	}
	action := s.Install
	if remove {
		action = s.Remove
	}
	if action == nil {
		return
	}
	s.Mutating, s.Removing, s.MutatingAt = true, remove, now
	s.run(parent, post, action, 10*time.Second, func(status Status, err error) {
		s.Mutating, s.Removing, s.MutatingAt = false, false, time.Time{}
		s.accept(status, err)
		done(err == nil)
	})
}

func knownProblem(err error) bool {
	return errors.Is(err, ErrManagedPackage) || errors.Is(err, ErrMissingBundle) || errors.Is(err, ErrConflict)
}

func (s *Session) accept(status Status, err error) {
	if status.Bin != "" || err == nil {
		s.Status = status
	}
	s.Managed = errors.Is(err, ErrManagedPackage)
	s.Missing = errors.Is(err, ErrMissingBundle)
	s.Conflict = errors.Is(err, ErrConflict)
	s.WriteFailed = err != nil && !knownProblem(err)
	s.Detail = ""
	if problem, ok := errors.AsType[*Problem](err); ok {
		s.Detail = problem.Detail
	}
}

func (s *Session) run(parent context.Context, post func(func()), action Action, timeout time.Duration, done func(Status, error)) {
	generation := s.generation
	go func() {
		ctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()
		status, err := action(ctx)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		post(func() {
			if parent.Err() == nil && generation == s.generation {
				done(status, err)
			}
		})
	}()
}
