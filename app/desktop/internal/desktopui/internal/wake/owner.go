// Package wake coalesces posts and deadlines on the UI thread of one opening.
package wake

import (
	"context"
	"sync"
	"time"
	"weak"

	"github.com/egoist/mygo/ui"
)

// Owner keeps only a weak reference to the mounted context. An application
// session can start before any controls are mounted.
type Owner struct {
	lifetime context.Context
	mu       sync.Mutex
	mounted  weak.Pointer[ui.Context]
	apply    func()
	posted   bool
	timer    *time.Timer
	due      time.Time
}

func New(lifetime context.Context) *Owner {
	owner := &Owner{lifetime: lifetime}
	context.AfterFunc(lifetime, owner.Close)
	return owner
}

func (l *Owner) Now() time.Time {
	l.mu.Lock()
	c := l.mounted.Value()
	l.mu.Unlock()
	if c != nil {
		return c.Now()
	}
	return time.Now()
}

// Bind moves background completions onto the window's retained UI thread.
// Keep the context weak, and coalesce completions that arrive before the post.
func (l *Owner) Bind(apply func()) {
	c := weak.Make(ui.Current())
	l.mu.Lock()
	if l.lifetime.Err() == nil {
		l.mounted = c
		l.apply = apply
		l.posted = false
	}
	l.mu.Unlock()
	ui.OnCleanup(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.mounted == c {
			l.mounted = weak.Pointer[ui.Context]{}
			l.apply = nil
			l.posted = false
		}
	})
}

func (l *Owner) Post() {
	l.mu.Lock()
	owner := l.mounted
	c := owner.Value()
	if c == nil || l.posted || l.lifetime.Err() != nil {
		l.mu.Unlock()
		return
	}
	l.posted = true
	l.mu.Unlock()
	c.Post(func() {
		l.mu.Lock()
		if l.mounted != owner {
			l.mu.Unlock()
			return
		}
		l.posted = false
		apply := l.apply
		l.mu.Unlock()
		if apply != nil && l.lifetime.Err() == nil {
			apply()
		}
	})
}

func (l *Owner) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
	l.due = time.Time{}
	l.mounted = weak.Pointer[ui.Context]{}
	l.apply = nil
	l.posted = false
}

// Schedule replaces the previous deadline. A zero deadline disarms it.
func (l *Owner) Schedule(due time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lifetime.Err() != nil || due.Equal(l.due) {
		return
	}
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
	l.due = due
	if !due.IsZero() {
		l.timer = time.AfterFunc(max(time.Millisecond, time.Until(due)), l.Post)
	}
}
