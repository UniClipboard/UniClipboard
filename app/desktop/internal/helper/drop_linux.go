package helper

import (
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/resident"
)

type dragKeys interface {
	holdSource
	DropButtonDown() bool
	DropModifiers(string) func() (bool, bool)
}
type xDrag struct{ dragKeys }

func init() {
	platformDrop = func(source holdSource) dropSource {
		if keys, ok := source.(dragKeys); ok {
			return xDrag{keys}
		}
		return nil
	}
}

func (d xDrag) PanelHoldChord(key string) func(bool) bool {
	sample := d.DropModifiers(key)
	return func(bool) bool {
		if sample == nil {
			return true
		}
		_, other := sample()
		return other
	}
}

// Sample only during an active XDND drag, including when the source
// keeps ownership after the mouse has been released.
func (d xDrag) WatchDropKey(key string, changed func(bool)) func() {
	read := d.HoldKey(key)
	var timer *time.Timer
	var generation uint64
	clear := func() {
		generation++
		if timer != nil {
			timer.Stop()
			timer = nil
		}
		changed(false)
	}
	remove := resident.WatchDrag(func(active bool) {
		clear()
		if !active {
			return
		}
		// Require an up sample before admitting a press within this drag.
		armed := false
		token := generation
		var tick func()
		tick = func() {
			if token != generation {
				return
			}
			down, ok := read()
			if !ok || !d.DropButtonDown() {
				clear()
				return
			}
			armed = armed || !down
			changed(armed && down)
			timer = time.AfterFunc(20*time.Millisecond, func() { resident.Post(tick) })
		}
		tick()
	})
	if remove == nil {
		return nil
	}
	return func() { remove(); clear() }
}
