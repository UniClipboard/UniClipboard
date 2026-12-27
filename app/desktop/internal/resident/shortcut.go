package resident

import (
	"errors"

	"github.com/uniclipboard/unic/app/desktop/internal/nativekey"
)

// Shortcuts owns ordinary hotkeys and temporary bindings on the event thread.
// Reject collisions even when the OS accepts duplicate registrations.
type Shortcuts struct {
	bound map[nativekey.Stroke]func()
}

var Keys Shortcuts

func (s *Shortcuts) Register(key string, fn func()) error {
	stroke, err := nativekey.Parse(key)
	if err != nil {
		return err
	}
	if s.bound[stroke] != nil {
		return errors.New("shortcut is already registered")
	}
	stop, err := registerKey(stroke, fn)
	if err != nil {
		return err
	}
	if s.bound == nil {
		s.bound = make(map[nativekey.Stroke]func())
	}
	s.bound[stroke] = stop
	return nil
}

func (s *Shortcuts) Unregister(key string) {
	stroke, err := nativekey.Parse(key)
	if err != nil {
		return
	}
	if stop := s.bound[stroke]; stop != nil {
		delete(s.bound, stroke)
		stop()
	}
}

func (*Shortcuts) Post(fn func()) { Post(fn) }
