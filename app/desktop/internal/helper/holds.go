package helper

import (
	"context"
	"time"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

// HoldKey resolves one configured key. An unavailable sample breaks continuity
// without counting as a release. Unsupported keys or sessions return nil.
type holdSource interface {
	HoldKey(key string) func() (down, available bool)
}

func (g *globalShortcuts) registerHold(hold desktopkeys.Hold, id string, trigger func()) func() {
	if g.holdSource == nil {
		return nil
	}
	read := g.holdSource.HoldKey(hold.Key)
	if read == nil {
		return nil
	}
	var ring *holdRing
	var chord func(bool) bool
	switch id {
	case desktopkeys.TogglePanel, desktopkeys.TogglePanelKeepFocus, desktopkeys.ShowFavorites:
		ring = g.holdRing
		if source, ok := g.holdSource.(interface{ PanelHoldChord(string) func(bool) bool }); ok {
			chord = source.PanelHoldChord(hold.Key)
		}
	}
	keyboardChord := chord
	chord = func(down bool) bool {
		if key := g.drop.claimed.Load(); down && key != nil && *key == hold.Key {
			return true
		}
		return keyboardChord != nil && keyboardChord(down)
	}
	return watchHold(g.ctx, hold, read, chord, g.holdHandler(id, trigger), ring)
}

func (g *globalShortcuts) holdHandler(id string, normal func()) func() {
	if g.panelHold != nil {
		switch id {
		case desktopkeys.TogglePanel:
			return func() { g.panelHold(host.PanelToggle) }
		case desktopkeys.ShowFavorites:
			return func() { g.panelHold(host.PanelFavorites) }
		}
	}
	return normal
}

// The action handlers only enqueue work. Drain the reader on removal so that
// a paused or replaced binding cannot dispatch a late activation.
func watchHold(parent context.Context, hold desktopkeys.Hold, read func() (bool, bool), chord func(bool) bool, trigger func(), ring *holdRing) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	down, available := read()
	armed := available && !down
	go func() {
		defer close(done)
		pollHold(ctx, hold, read, chord, trigger, ring, armed)
	}()
	return func() {
		cancel()
		<-done
	}
}

func pollHold(ctx context.Context, hold desktopkeys.Hold, read func() (bool, bool), chord func(bool) bool, trigger func(), ring *holdRing, armed bool) {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	var started time.Time
	// Let ordinary shortcut taps pass without starting a redraw worker.
	// Animate only the remaining interval, keeping the activation deadline.
	delay := min(200*time.Millisecond, hold.Duration/2)
	indicator := hold
	indicator.Duration -= delay
	showing := false
	clearPress := func() {
		if showing {
			ring.update(indicator, time.Time{})
			showing = false
		}
		started = time.Time{}
	}
	defer clearPress()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		down, available := read()
		if !available || !down {
			if available && chord != nil {
				chord(false) // Refresh the baseline only on an observable release.
			}
			armed = available
			clearPress()
			continue
		}
		if !armed {
			continue
		}
		// A chord wins even on the activation tick. Only releasing the
		// configured key can arm a new press.
		if chord != nil && chord(true) {
			armed = false
			clearPress()
			continue
		}
		if started.IsZero() {
			started = time.Now()
		} else if time.Since(started) >= hold.Duration && ctx.Err() == nil {
			armed = false
			clearPress()
			trigger()
			continue
		}
		if ring != nil && time.Since(started) >= delay {
			showing = true
			ring.update(indicator, started.Add(delay))
		}
	}
}
