package main

import (
	"testing"
	"testing/synctest"
	"time"

	panelui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/panel"
)

func TestPanelHeapRelease(t *testing.T) {
	for _, mode := range []string{"hot", "low"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := panelIdleLifetime{keepAlive: mode == "hot"}
				var calls int
				reclaim := func() { calls++ }
				p.touch() // Prewarm.
				time.Sleep(2 * time.Second)
				p.viewReleased(reclaim)
				time.Sleep(500 * time.Millisecond)
				p.cancelReclaim() // Rapid reopen.
				time.Sleep(2 * time.Second)
				synctest.Wait()
				if calls != 0 {
					t.Fatal("reclaimed during prewarm or reopen")
				}
				p.viewReleased(reclaim)
				time.Sleep(3 * time.Second)
				synctest.Wait()
				if calls != 1 || p.deadline.IsZero() != p.keepAlive {
					t.Fatalf("releases = %d, deadline = %v", calls, p.deadline)
				}
				p.viewReleased(reclaim)
				p.stop()
				p.viewReleased(reclaim)
				time.Sleep(2 * time.Second)
				synctest.Wait()
				if calls != 1 {
					t.Fatal("reclaimed after shutdown")
				}
			})
		})
	}
}

func TestPanelIdleLifetimeLowOccupancyRetires(t *testing.T) {
	var retired bool
	p := panelIdleLifetime{
		dispatch:  func(fn func()) { fn() },
		canRetire: func() bool { return true },
		retire:    func() { retired = true },
	}
	p.touch()
	p.timer.Stop()
	p.deadline = time.Now().Add(-time.Second)
	p.expire()
	if !retired {
		t.Fatal("low-occupancy panel did not retire")
	}
}

func TestPanelIdleLifetimeHotCacheStaysResident(t *testing.T) {
	var retired bool
	p := panelIdleLifetime{
		dispatch:  func(fn func()) { fn() },
		canRetire: func() bool { return true },
		retire:    func() { retired = true },
		keepAlive: true,
	}
	p.touch()
	if !p.deadline.IsZero() {
		t.Fatal("hot-cache panel scheduled an idle deadline")
	}
	p.expire()
	if retired {
		t.Fatal("hot-cache panel retired")
	}
}

func TestPanelIdleLifetimeSwitchingToLowStartsIdleWindow(t *testing.T) {
	var retired bool
	p := panelIdleLifetime{
		dispatch:  func(fn func()) { fn() },
		canRetire: func() bool { return true },
		retire:    func() { retired = true },
		keepAlive: true,
	}
	p.setKeepAlive(false)
	if p.deadline.IsZero() {
		t.Fatal("switching to low occupancy did not set an idle deadline")
	}
	p.timer.Stop()
	p.deadline = time.Now().Add(-time.Second)
	p.expire()
	if !retired {
		t.Fatal("switching to low occupancy did not start retirement")
	}
}

func TestPanelIdleLifetimeCannotRetireWhileClipboardIsHeld(t *testing.T) {
	var retired bool
	canRetire := false
	p := panelIdleLifetime{
		dispatch:  func(fn func()) { fn() },
		canRetire: func() bool { return canRetire },
		retire:    func() { retired = true },
	}
	p.deadline = time.Now().Add(-time.Second)
	p.expire()
	if retired {
		t.Fatal("panel retired while resources were held")
	}
	canRetire = true
	p.deadline = time.Now().Add(-time.Second)
	p.expire()
	if !retired {
		t.Fatal("panel did not retire after resources were released")
	}
}

func TestDropRoleRelease(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		warm, hot, busy, expire bool
	}{
		{"cold", false, false, false, true},
		{"existing clipboard", true, false, false, false},
		{"hot", false, true, false, false},
		{"owns clipboard", false, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			deadline := time.Now().Add(time.Minute)
			p := panelCommands{usedClipboard: tc.warm, idle: panelIdleLifetime{deadline: deadline, keepAlive: tc.hot, canRetire: func() bool { return !tc.busy }, retire: func() { calls++ }}}
			p.releaseDrop()
			p.releaseDrop()
			if p.idle.retiring != tc.expire || (calls == 1) != tc.expire || p.idle.deadline != deadline || p.idle.timer != nil || p.idle.heapTimer != nil {
				t.Fatalf("unexpected retirement count %d", calls)
			}
		})
	}
}

func TestDropSettingsRetirement(t *testing.T) {
	p := panelCommands{panel: &panelui.ProcessPanel{}, pendingSettings: 1}
	retired := 0
	p.idle.canRetire = func() bool { return p.canRetire(nil) }
	p.idle.retire = func() { retired++ }
	p.releaseDrop()
	if retired != 0 {
		t.Fatal("retired before handing off settings")
	}
	p.pendingSettings--
	p.releaseDrop()
	if retired != 1 {
		t.Fatal("cold role retained after settings opened")
	}
}
