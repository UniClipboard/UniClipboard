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
	motion  func(int, int, bool)
}

func (d *fakeDrag) DropButtonDown() bool { return d.left }
func (d *fakeDrag) WatchDrop(_ string, f func(bool), motion func(int, int, bool)) func() {
	d.changed = f
	d.motion = motion
	return func() { d.changed = nil; d.motion = nil }
}

func TestDropGesture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := &fakeDrag{}
		cfg := preferences.DesktopDrop{ShakeStrength: "medium", Enabled: true, Key: "alt", HoldMS: 500}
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
	g.bindDrop(preferences.DesktopDrop{ShakeStrength: "medium", Enabled: true, Key: "alt", HoldMS: 500}, false, func() { b.Fatal("unexpected drop") })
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

func TestDropMotionReplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := &fakeDrag{left: true}
		g := globalShortcuts{ctx: t.Context(), holdSource: keys}
		cfg := preferences.DesktopDrop{ShakeStrength: "medium", Enabled: true, Key: "alt", HoldMS: 500}
		opens := 0
		fire := func() { opens++ }
		g.bindDrop(cfg, false, fire)
		defer g.drop.stop()
		for _, tc := range []struct {
			name string
			path []int
			ms   int
			want int
		}{
			{"cross-screen", []int{0, 400, 1500, 3500, 3400, 3410}, 60, 0},
			{"fine", []int{0, 17, -10, 16, -8, 12}, 40, 0},
			{"turn", []int{0, 60, 120, 40, -30}, 80, 0},
			{"slow", []int{0, 60, 0, 60}, 240, 0},
			{"overshoot", []int{0, 420, 365, 405}, 90, 0},
			{"short", []int{0, 36, 0, 36, 0, 36}, 100, 1},
			{"long", []int{0, 130, -10, 130, 0}, 110, 1},
		} {
			before := opens
			for _, x := range tc.path {
				keys.motion(x, 0, true)
				time.Sleep(time.Duration(tc.ms) * time.Millisecond)
			}
			keys.motion(0, 0, false)
			if opens-before != tc.want {
				t.Errorf("%s: opens %d", tc.name, opens-before)
			}
		}
		before := opens
		keys.motion(0, 0, true)
		keys.motion(45, 0, true)
		keys.motion(0, 0, true)
		keys.motion(0, 0, false)
		keys.motion(45, 0, true)
		stale := keys.motion
		g.bindDrop(cfg, true, fire)
		for _, x := range []int{0, 60, 0, 60} {
			stale(x, 0, true)
		}
		if opens != before {
			t.Fatal("release or pause leaked motion")
		}
		cfg.DisableHold = true
		g.bindDrop(cfg, false, fire)
		for _, x := range []int{0, 60, 0, 60} {
			keys.motion(x, 0, true)
			time.Sleep(90 * time.Millisecond)
		}
		if opens != before+1 {
			t.Fatal("shake alone")
		}
		for _, level := range []struct {
			name     string
			distance int
		}{{"light", 20}, {"medium", 30}, {"strong", 45}} {
			cfg.ShakeStrength = level.name
			g.bindDrop(cfg, false, fire)
			for _, span := range []int{level.distance - 1, level.distance} {
				count := opens
				for _, x := range []int{0, span, 0, span, 0, span} {
					keys.motion(x, 0, true)
					time.Sleep(90 * time.Millisecond)
				}
				keys.motion(0, 0, false)
				want := 0
				if span == level.distance {
					want = 1
				}
				if opens-count != want {
					t.Errorf("%s %d: opens %d want %d", level.name, span, opens-count, want)
				}
			}
		}
		cfg.DisableHold = false
		cfg.DisableShake = true
		g.bindDrop(cfg, false, fire)
		if keys.motion != nil {
			t.Fatal("disabled motion still watched")
		}
	})
}
