package helper

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/internal/preferences"
)

type fakeDrag struct {
	chordSource
	left    bool
	changed func(bool)
}

func (d *fakeDrag) DropButtonDown() bool { return d.left }
func (d *fakeDrag) WatchDropKey(_ string, f func(bool)) func() {
	d.changed = f
	return func() { d.changed = nil }
}

func TestDropGesture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := &fakeDrag{}
		cfg := preferences.DesktopDrop{Enabled: true, Key: "alt", HoldMS: 500}
		g := globalShortcuts{ctx: t.Context(), holdSource: keys}
		// Serialize timer callbacks with key events just like resident.Post.
		posted := make(chan func(), 1)
		g.drop.post = func(fn func()) { posted <- fn }
		var opens, normal int
		fire := func() { opens++ }
		g.bindDrop(cfg, false, fire)
		defer g.drop.stop()
		wait := func(ms int) {
			deadline := time.After(time.Duration(ms) * time.Millisecond)
			for {
				select {
				case fn := <-posted:
					fn()
				case <-deadline:
					synctest.Wait()
					select {
					case fn := <-posted:
						fn()
					default:
					}
					return
				}
			}
		}
		press := func(down bool) { keys.down.Store(down); keys.changed(down) }
		if g.drop.timer != nil || keys.changed == nil {
			t.Fatal("idle registration")
		}
		stop := g.registerHold(desktopkeys.Hold{Key: cfg.Key, Duration: 500 * time.Millisecond}, desktopkeys.TogglePanel, func() { normal++ })
		defer stop()
		press(true)
		keys.left = true
		wait(600)
		if opens != 0 || normal != 1 {
			t.Fatal("modifier before mouse must preserve keyboard binding")
		}
		press(false)
		wait(40)
		press(true)
		wait(499)
		if opens != 0 {
			t.Fatal("early activation")
		}
		wait(701)
		if opens != 1 || normal != 1 || g.drop.timer != nil {
			t.Fatal("drag must claim exactly one action")
		}
		press(false)
		wait(40)
		press(true)
		wait(220)
		keys.left = false
		wait(600)
		if opens != 1 || normal != 1 || g.drop.timer != nil {
			t.Fatal("early mouse release")
		}
		press(false)
		wait(40)
		keys.left = true
		press(true)
		keys.tab.Store(true)
		wait(600)
		if opens != 1 || normal != 1 || g.drop.timer != nil {
			t.Fatal("chord must cancel")
		}
		press(false)
		wait(40)
		keys.tab.Store(false)
		press(true)
		wait(300)
		stop()
		g.bindDrop(cfg, true, fire)
		wait(600)
		if opens != 1 || keys.changed != nil || g.drop.timer != nil || g.drop.claimed.Load() != nil {
			t.Fatal("stale activation after pause")
		}
	})
}

func BenchmarkDropUnclaimedModifier(b *testing.B) {
	keys := &fakeDrag{}
	g := globalShortcuts{ctx: b.Context(), holdSource: keys}
	g.bindDrop(preferences.DesktopDrop{Enabled: true, Key: "alt", HoldMS: 500}, false, func() { b.Fatal("unexpected drop") })
	defer g.drop.stop()
	b.ReportAllocs()
	for b.Loop() {
		keys.changed(true)
		keys.changed(false)
	}
	if g.drop.timer != nil || g.drop.ring != nil || g.drop.claimed.Load() != nil {
		b.Fatal("retained work")
	}
}
