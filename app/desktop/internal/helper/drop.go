package helper

import (
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/resident"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/internal/preferences"
)

// Native callbacks and delayed samples run on the resident event thread.
// Only the existing keyboard-only hold reader consults the atomic claim.
type dropSource interface {
	holdSource
	DropButtonDown() bool
	WatchDrop(string, func(bool), func(int, int, bool)) func()
	PanelHoldChord(string) func(bool) bool
}

var platformDrop func(holdSource) dropSource

type dropGesture struct {
	post       func(func())
	cfg        preferences.DesktopDrop
	claimed    atomic.Pointer[string]
	remove     func()
	timer      *time.Timer
	indicator  desktopkeys.Hold
	ring       *holdRing
	generation uint64
}

func (d *dropGesture) clear() {
	d.generation++
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	if d.ring != nil {
		d.ring.update(d.indicator, time.Time{})
		d.ring = nil
	}
}

func (d *dropGesture) stop() {
	if d.remove != nil {
		d.remove()
		d.remove = nil
	}
	d.clear()
	d.claimed.Store(nil)
}

func (g *globalShortcuts) bindDrop(cfg preferences.DesktopDrop, paused bool, fire func()) {
	d := &g.drop
	if !paused && d.remove != nil && d.cfg == cfg {
		return
	}
	d.stop()
	if paused || !cfg.Enabled || !cfg.Valid() {
		return
	}
	source, ok := g.holdSource.(dropSource)
	if !ok && platformDrop != nil {
		source = platformDrop(g.holdSource)
	}
	if source == nil {
		return
	}
	d.cfg = cfg
	var shake dropShake
	var opened, stopped, tracking bool
	open := func() {
		if !opened && !stopped && g.ctx.Err() == nil {
			opened = true
			d.clear()
			fire()
		}
	}
	var motion func(int, int, bool)
	if !cfg.DisableShake {
		travel := shakeTravelSquared(cfg.ShakeStrength)
		motion = func(x, y int, active bool) {
			if stopped {
				return
			}
			if !active {
				tracking = false
				shake = dropShake{}
				opened = false
				d.clear()
				return
			}
			tracking = true
			if !opened && shake.move(x, y, time.Now(), travel) && source.DropButtonDown() {
				open()
			}
		}
	}
	var keyChanged func(bool)
	if !cfg.DisableHold {
		keyChanged = g.dropHold(source, cfg, func() {
			if !tracking {
				fire()
			} else {
				open()
			}
		})
	}
	if motion == nil && keyChanged == nil {
		return
	}
	if remove := source.WatchDrop(cfg.Key, keyChanged, motion); remove != nil {
		d.remove = func() { stopped = true; remove() }
	}
}

func (g *globalShortcuts) dropHold(source dropSource, cfg preferences.DesktopDrop, fire func()) func(bool) {
	d := &g.drop
	read := source.HoldKey(cfg.Key)
	if read == nil {
		return nil
	}
	down, available := read()
	down = down || !available
	post := d.post
	if post == nil {
		post = resident.Post
	}
	return func(pressed bool) {
		if down == pressed {
			return
		}
		down = pressed
		d.clear()
		d.claimed.Store(nil)
		if !pressed || !source.DropButtonDown() {
			return
		}
		d.claimed.Store(&cfg.Key)
		duration := time.Duration(cfg.HoldMS) * time.Millisecond
		delay := min(duration/2, 200*time.Millisecond)
		d.indicator = desktopkeys.Hold{Key: "drop", Duration: duration - delay}
		chord := source.PanelHoldChord(cfg.Key)
		start := time.Now()
		token := d.generation
		var sample func()
		sample = func() {
			if d.generation != token {
				return
			}
			key, available := read()
			if !key || !available || !source.DropButtonDown() || chord(true) || g.ctx.Err() != nil {
				d.clear()
				return
			}
			elapsed := time.Since(start)
			if elapsed >= duration {
				d.clear()
				fire()
				return
			}
			if elapsed >= delay && g.holdRing != nil {
				d.ring = g.holdRing
				d.ring.update(d.indicator, start.Add(delay))
			}
			d.timer = time.AfterFunc(min(20*time.Millisecond, duration-elapsed), func() { post(sample) })
		}
		d.timer = time.AfterFunc(20*time.Millisecond, func() { post(sample) })
	}
}
