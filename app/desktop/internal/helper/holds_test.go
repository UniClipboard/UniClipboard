package helper

import (
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

func TestPanelHoldFeedback(t *testing.T) {
	for _, tc := range []struct{ duration, delay time.Duration }{
		{500 * time.Millisecond, 200 * time.Millisecond},
		{240 * time.Millisecond, 120 * time.Millisecond},
	} {
		t.Run(tc.duration.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var down atomic.Bool
				var opens, paints, fires atomic.Int32
				ring := &holdRing{
					onMain: func(f func()) { paints.Add(1); f() },
					open:   func() *quickpanel.HoldSurface { opens.Add(1); return nil },
				}
				stop := watchHold(t.Context(), desktopkeys.Hold{Key: "super", Duration: tc.duration},
					func() (bool, bool) { return down.Load(), true }, nil, func() { fires.Add(1) }, ring)
				defer stop()
				advance := func(d time.Duration) {
					time.Sleep(d)
					synctest.Wait()
				}
				const tick = 20 * time.Millisecond
				synctest.Wait()
				down.Store(true)
				advance(tc.delay)
				down.Store(false)
				advance(tick)
				down.Store(true)
				advance(tc.delay)
				if paints.Load() != 0 || fires.Load() != 0 {
					t.Fatalf("short press or restart caused %d paints, %d actions", paints.Load(), fires.Load())
				}
				advance(tick)
				end, span := ring.next()
				if opens.Load() != 1 || span != tc.duration-tc.delay || time.Until(end) != span {
					t.Fatalf("opens=%d span=%v remaining=%v", opens.Load(), span, time.Until(end))
				}
				advance(span - tick)
				if fires.Load() != 0 {
					t.Fatal("activated early")
				}
				advance(tick)
				if fires.Load() != 1 || ring.wake != nil {
					t.Fatalf("at deadline got %d actions, worker active=%t", fires.Load(), ring.wake != nil)
				}
			})
		})
	}
}

type chordSource struct{ down, tab atomic.Bool }

func (s *chordSource) HoldKey(string) func() (bool, bool) {
	return func() (bool, bool) { return s.down.Load(), true }
}

func (s *chordSource) PanelHoldChord(string) func(bool) bool {
	return func(down bool) bool { return down && s.tab.Load() }
}

func TestPanelHoldChordRequiresRelease(t *testing.T) {
	const tick = 20 * time.Millisecond
	const duration = 500 * time.Millisecond
	for _, chordAt := range []time.Duration{0, 100 * time.Millisecond, 300 * time.Millisecond, duration} {
		t.Run(chordAt.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				keys := &chordSource{}
				var opens, fires atomic.Int32
				ring := &holdRing{
					onMain: func(f func()) { f() },
					open:   func() *quickpanel.HoldSurface { opens.Add(1); return nil },
				}
				g := globalShortcuts{ctx: t.Context(), holdSource: keys, holdRing: ring}
				stop := g.registerHold(desktopkeys.Hold{Key: "super", Duration: duration},
					desktopkeys.TogglePanel, func() { fires.Add(1) })
				defer stop()
				advance := func(d time.Duration) {
					time.Sleep(d)
					synctest.Wait()
				}
				synctest.Wait()
				keys.down.Store(true)
				advance(chordAt)
				keys.tab.Store(true)
				advance(tick)
				if ring.wake != nil || ring.attempted || (opens.Load() != 0) != (chordAt > 200*time.Millisecond) {
					t.Fatalf("opens=%d, ring still active=%t", opens.Load(), ring.attempted)
				}
				keys.tab.Store(false)
				advance(2 * duration)
				if fires.Load() != 0 || ring.wake != nil {
					t.Fatal("chord activated the panel or resumed the hold")
				}
				keys.down.Store(false)
				advance(tick)
				keys.down.Store(true)
				advance(duration + tick)
				if fires.Load() != 1 {
					t.Fatalf("fresh hold fired %d times", fires.Load())
				}
			})
		})
	}
}

func TestPanelHoldRouting(t *testing.T) {
	for id, want := range map[string]host.PanelAction{
		desktopkeys.TogglePanel:          host.PanelToggle,
		desktopkeys.ShowFavorites:        host.PanelFavorites,
		desktopkeys.TogglePanelKeepFocus: "",
		desktopkeys.ShowMain:             "",
	} {
		var got host.PanelAction
		normal := 0
		g := globalShortcuts{panelHold: func(a host.PanelAction) { got = a }}
		g.holdHandler(id, func() { normal++ })()
		if got != want || (normal == 1) != (want == "") {
			t.Errorf("%s: got %q, normal calls %d", id, got, normal)
		}
	}
}
