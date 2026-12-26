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

type activeHold struct {
	action   string
	duration time.Duration
	stop     func()
}

func (g *globalShortcuts) applyHolds(handlers map[string]func()) {
	var next map[string]activeHold
	for _, b := range g.plan {
		key := b.hold.Key
		if key == "" || g.holdSource == nil || handlers[b.actionID] == nil {
			continue
		}
		if next == nil {
			next = make(map[string]activeHold)
		}
		if old, ok := g.holds[key]; ok {
			delete(g.holds, key)
			if old.action == b.actionID && old.duration == b.hold.Duration {
				next[key] = old
				continue
			}
			old.stop()
		}
		if read := g.holdSource.HoldKey(key); read != nil {
			var ring *holdRing
			switch b.actionID {
			case desktopkeys.TogglePanel, desktopkeys.TogglePanelKeepFocus, desktopkeys.ShowFavorites:
				ring = g.holdRing
			}
			stop := watchHold(g.ctx, b.hold, read, g.holdHandler(b.actionID, handlers[b.actionID]), ring)
			next[key] = activeHold{b.actionID, b.hold.Duration, stop}
		}
	}
	for _, old := range g.holds {
		old.stop()
	}
	g.holds = next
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
func watchHold(parent context.Context, hold desktopkeys.Hold, read func() (bool, bool), trigger func(), ring *holdRing) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	down, available := read()
	armed := available && !down
	go func() {
		defer close(done)
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		var started time.Time
		clearPress := func() {
			if !started.IsZero() && ring != nil {
				ring.update(hold, time.Time{})
			}
			started = time.Time{}
		}
		defer clearPress()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				down, available := read()
				if !available || !down {
					armed = available
					clearPress()
					continue
				}
				if !armed {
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
				if ring != nil {
					ring.update(hold, started)
				}
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}
