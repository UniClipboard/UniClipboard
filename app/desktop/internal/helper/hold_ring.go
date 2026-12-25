package helper

import (
	"sync"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

// All panel holds share one indicator. A busy main thread must never delay
// sampling or block stop(), which is itself called on that thread.
type holdRing struct {
	mu     sync.Mutex
	active map[desktopkeys.Hold]time.Time
	wake   chan struct{}

	onMain func(func())
	open   func() *quickpanel.HoldSurface

	// Main thread only. Try once per gesture even when no display is available.
	attempted bool
	surface   *quickpanel.HoldSurface
}

func (r *holdRing) update(hold desktopkeys.Hold, started time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.wake == nil {
		r.active = make(map[desktopkeys.Hold]time.Time)
		r.wake = make(chan struct{}, 1)
		go r.run(r.wake)
	}
	if started.IsZero() {
		delete(r.active, hold)
	} else {
		r.active[hold] = started
	}
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Coalesce samples into one pending redraw. There is no animation timer,
// display polling or worker between presses.
func (r *holdRing) run(wake <-chan struct{}) {
	for range wake {
		r.onMain(r.paint)
		r.mu.Lock()
		if len(r.active) == 0 && len(wake) == 0 {
			r.wake, r.active = nil, nil
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
	}
}

// When two configured keys overlap, show the action that will fire first.
func (r *holdRing) next() (time.Time, time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var deadline time.Time
	var duration time.Duration
	for hold, started := range r.active {
		if end := started.Add(hold.Duration); deadline.IsZero() || end.Before(deadline) {
			deadline, duration = end, hold.Duration
		}
	}
	return deadline, duration
}

func (r *holdRing) paint() {
	end, duration := r.next()
	if !r.attempted && time.Until(end) > 0 {
		r.attempted = true
		r.surface = r.open()
		// A release or rebind may have arrived during native creation.
		end, duration = r.next()
	}
	remaining := time.Until(end)
	if remaining <= 0 {
		r.hide()
	} else if r.surface != nil {
		r.surface.Draw(1 - float64(remaining)/float64(duration))
	}
}

func (r *holdRing) hide() {
	r.attempted = false
	if r.surface != nil {
		r.surface.Close()
		r.surface = nil
	}
}
