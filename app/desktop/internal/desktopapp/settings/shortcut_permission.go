package settings

import (
	"context"
	"time"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
)

// shortcutPermission is scoped to one opening. The owner may replace
// the host while either a read or a settings action is in flight.
type shortcutPermission struct {
	model.ShortcutStatus
	parent     context.Context
	post       func(func())
	generation uint64
	read       func(context.Context) (string, error)
	open       func(context.Context) error
}

func NewShortcutPermission(parent context.Context, post func(func())) model.ShortcutPermission {
	s := &shortcutPermission{parent: parent, post: post}
	return model.ShortcutPermission{
		ShortcutStatus: &s.ShortcutStatus, Configure: s.configure, Refresh: s.refresh, OpenSettings: s.openSettings,
	}
}

func (s *shortcutPermission) configure(read func(context.Context) (string, error), open func(context.Context) error) {
	s.generation++
	s.read, s.open = read, open
	s.ShortcutStatus = model.ShortcutStatus{Status: "unknown", CanOpen: open != nil}
}

func (s *shortcutPermission) refresh(failed func()) {
	if s.parent.Err() != nil || s.Loading {
		return
	}
	if s.read == nil {
		s.Status, s.Loaded = "unsupported", true
		return
	}
	s.Loading = true
	read, generation := s.read, s.generation
	go func() {
		ctx, cancel := context.WithTimeout(s.parent, 5*time.Second)
		defer cancel()
		status, err := read(ctx)
		ok := err == nil && ctx.Err() == nil
		switch status {
		case "granted", "denied", "unknown", "unsupported":
		default:
			ok = false
		}
		if !ok {
			status = "unknown"
		}
		s.post(func() {
			if s.parent.Err() != nil || s.generation != generation {
				return
			}
			s.Loading, s.Loaded, s.Status = false, true, status
			s.NextRead = time.Now().Add(5 * time.Second)
			if !ok {
				failed()
			}
		})
	}()
}

func (s *shortcutPermission) openSettings(done func(bool)) {
	if s.parent.Err() != nil || s.Opening || s.open == nil {
		return
	}
	s.Opening = true
	open, generation := s.open, s.generation
	go func() {
		ctx, cancel := context.WithTimeout(s.parent, 5*time.Second)
		defer cancel()
		ok := open(ctx) == nil && ctx.Err() == nil
		s.post(func() {
			if s.parent.Err() != nil || s.generation != generation {
				return
			}
			s.Opening = false
			done(ok)
		})
	}()
}
