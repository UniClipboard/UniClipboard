// Package commands coordinates inspection and explicit changes to bundled CLI
// commands. Only the host knows how to examine or modify the user's bin.
package commands

import (
	"context"
	"errors"
	"time"

	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/commands"
)

type Session struct {
	port.SessionState
	generation uint64
}

func (s *Session) Configure(read, install, remove port.Action) {
	*s = Session{generation: s.generation + 1}
	s.Read, s.Install, s.Remove = read, install, remove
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
	s.run(parent, post, s.Read, 5*time.Second, func(status port.Status, err error) {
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
	s.run(parent, post, action, 10*time.Second, func(status port.Status, err error) {
		s.Mutating, s.Removing, s.MutatingAt = false, false, time.Time{}
		s.accept(status, err)
		done(err == nil)
	})
}

func knownProblem(err error) bool {
	return errors.Is(err, port.ErrManagedPackage) || errors.Is(err, port.ErrMissingBundle) || errors.Is(err, port.ErrConflict)
}

func (s *Session) accept(status port.Status, err error) {
	if status.Bin != "" || err == nil {
		s.Status = status
	}
	s.Managed = errors.Is(err, port.ErrManagedPackage)
	s.Missing = errors.Is(err, port.ErrMissingBundle)
	s.Conflict = errors.Is(err, port.ErrConflict)
	s.WriteFailed = err != nil && !knownProblem(err)
	s.Detail = ""
	if problem, ok := errors.AsType[*port.Problem](err); ok {
		s.Detail = problem.Detail
	}
}

func (s *Session) run(parent context.Context, post func(func()), action port.Action, timeout time.Duration, done func(port.Status, error)) {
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

func (s *Session) Bind() port.Session {
	return port.Session{SessionState: &s.SessionState, SessionActions: s}
}
